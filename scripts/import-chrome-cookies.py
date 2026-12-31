#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import tempfile

WANTED = ["sessionid", "csrftoken", "ds_user_id", "datr", "mid", "ig_did", "rur", "ig_nrcb", "ps_l", "ps_n", "wd"]
REQUIRED = ["sessionid", "csrftoken", "ds_user_id"]


def chrome_dir():
    if sys.platform == "darwin":
        return os.path.expanduser("~/Library/Application Support/Google/Chrome")
    if sys.platform.startswith("win"):
        return os.path.join(os.environ.get("LOCALAPPDATA", ""), "Google", "Chrome", "User Data")
    return os.path.expanduser("~/.config/google-chrome")


def profile_dirs(chrome, only=None):
    entries = []
    if only:
        path = os.path.join(chrome, only)
        if os.path.isdir(path):
            entries.append((only, path))
        return entries
    for name in sorted(os.listdir(chrome)):
        path = os.path.join(chrome, name)
        if (name == "Default" or name.startswith("Profile ")) and os.path.isfile(os.path.join(path, "Cookies")):
            entries.append((name, path))
    return entries


def instagram_rows(profile_path):
    fd, copy = tempfile.mkstemp(prefix="ig-cookies-", suffix=".sqlite")
    os.close(fd)
    try:
        shutil.copy2(os.path.join(profile_path, "Cookies"), copy)
        for suffix in ("-journal", "-wal", "-shm"):
            src = os.path.join(profile_path, "Cookies" + suffix)
            if os.path.exists(src):
                shutil.copy2(src, copy + suffix)
        con = sqlite3.connect("file:%s?mode=ro&immutable=1" % copy, uri=True)
        rows = con.execute("select name, host_key, encrypted_value, value, expires_utc from cookies where host_key like '%instagram.com'").fetchall()
        con.close()
        return rows
    finally:
        for path in (copy, copy + "-journal", copy + "-wal", copy + "-shm"):
            if os.path.exists(path):
                os.unlink(path)


def storage_key():
    if sys.platform == "darwin":
        try:
            result = subprocess.run(["security", "find-generic-password", "-s", "Chrome Safe Storage", "-w"], capture_output=True, timeout=300)
        except subprocess.TimeoutExpired:
            sys.exit("the macOS Keychain prompt was not answered; allow access to Chrome Safe Storage and retry")
        if result.returncode != 0 or not result.stdout:
            sys.exit("could not read the Chrome Safe Storage key from the macOS Keychain")
        return result.stdout.rstrip(b"\n")
    if sys.platform.startswith("win"):
        try:
            import ctypes
            import ctypes.wintypes

            class BLOB(ctypes.Structure):
                _fields_ = [("cbData", ctypes.wintypes.DWORD), ("pbData", ctypes.POINTER(ctypes.c_char))]

            blob_in = BLOB(ctypes.sizeof("v10") + 2, ctypes.create_string_buffer(b"v10\x00"))
            blob_out = BLOB()
            if ctypes.windll.crypt32.CryptUnprotectData(ctypes.byref(blob_in), None, None, None, None, 0, ctypes.byref(blob_out)) == 0:
                sys.exit("could not decrypt the Chrome Safe Storage key with DPAPI")
            raw = ctypes.string_at(blob_out.pbData, blob_out.cbData)
            ctypes.windll.kernel32.LocalFree(blob_out.pbData)
            return raw
        except Exception as error:
            sys.exit("could not read the Chrome Safe Storage key: %s" % error)
    return b"peanuts"


def derive_key(password):
    if sys.platform == "darwin":
        return hashlib.pbkdf2_hmac("sha1", password, b"saltysalt", 1003, 16)
    return hashlib.pbkdf2_hmac("sha1", password, b"saltysalt", 1, 16)


def aes_decrypt(key, ciphertext):
    fd, path = tempfile.mkstemp(prefix="ig-enc-", suffix=".bin")
    os.close(fd)
    try:
        with open(path, "wb") as handle:
            handle.write(ciphertext)
        result = subprocess.run(["openssl", "enc", "-d", "-aes-128-cbc", "-K", key.hex(), "-iv", (b" " * 16).hex(), "-in", path], capture_output=True)
    finally:
        os.unlink(path)
    if result.returncode != 0:
        raise ValueError("openssl could not decrypt the value")
    return result.stdout


def decrypt(rows, password):
    key = derive_key(password)
    values = {}
    for name, host, encrypted, plain, _ in rows:
        if name not in WANTED or name in values:
            continue
        if not encrypted:
            values[name] = plain.decode()
            continue
        prefix, body = encrypted[:3], encrypted[3:]
        if prefix == b"v10":
            cipher_key = key
        elif prefix == b"v20":
            cipher_key = hashlib.sha256(key + hashlib.sha256(host.lower().encode()).digest()).digest()[:16]
        else:
            raise ValueError("unknown cookie encryption prefix %r" % prefix)
        value = aes_decrypt(cipher_key, body)
        domain_hash = hashlib.sha256(host.lower().encode()).digest()
        if len(value) > 32 and value[:32] == domain_hash:
            value = value[32:]
        try:
            values[name] = value.decode("utf-8")
        except UnicodeDecodeError:
            raise ValueError("cookie %s did not decode" % name)
    return values


def usable(values):
    if any(values.get(name, "") == "" for name in REQUIRED):
        return False
    if not values["ds_user_id"].isdigit():
        return False
    return True


def main():
    parser = argparse.ArgumentParser(description="Import an Instagram session from Chrome into a cookies file for instagram-go")
    parser.add_argument("--profile", help='Chrome profile folder, for example "Profile 1"; default: the profile with a logged-in Instagram session')
    parser.add_argument("--out", default="instagram-cookies.json", help="output file (default: instagram-cookies.json)")
    parser.add_argument("--chrome-dir", help="Chrome user data folder (default: the standard location)")
    args = parser.parse_args()

    chrome = args.chrome_dir or chrome_dir()
    if not os.path.isdir(chrome):
        sys.exit("Chrome data folder not found: %s" % chrome)
    password = storage_key()
    chosen = None
    skipped = []
    for name, path in profile_dirs(chrome, args.profile):
        rows = instagram_rows(path)
        if not any(row[0] == "sessionid" for row in rows):
            skipped.append(name)
            continue
        values = decrypt(rows, password)
        if usable(values):
            chosen = (name, values)
            break
        skipped.append(name)
    if chosen is None:
        sys.exit("no Chrome profile with a logged-in Instagram session was found; sign in to instagram.com in Chrome first")
    name, values = chosen
    missing = [wanted for wanted in WANTED if wanted not in values]
    for wanted in REQUIRED:
        if wanted not in values:
            sys.exit("profile %s is missing the %s cookie; sign in again" % (name, wanted))
    fd = os.open(args.out, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as handle:
        json.dump({wanted: values[wanted] for wanted in WANTED if wanted in values}, handle, indent=1)
    os.chmod(args.out, 0o600)
    print("imported the Instagram session from Chrome profile %s" % name)
    print("wrote %s with %d cookies%s" % (args.out, len(WANTED) - len(missing), " (missing: %s)" % ", ".join(missing) if missing else ""))
    print("check it with: go run ./cmd/instagram-whoami %s" % args.out)
    if skipped:
        print("profiles without a logged-in session: %s" % ", ".join(skipped))


if __name__ == "__main__":
    main()
