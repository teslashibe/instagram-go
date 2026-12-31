---
name: instagram-go
description: Import a person's Instagram session from Chrome into instagram-cookies.json, check it with cmd/instagram-whoami and start calling the instagram-go client. Use when someone wants to use instagram-go with their own Instagram login, import Instagram cookies, confirm an Instagram session works, or build something on the Instagram Go client.
---

# instagram-go session setup

Work in the instagram-go checkout. Never print cookie values, never commit a cookies file (the repo gitignores `instagram-cookies*.json`), and make one Instagram request at a time.

## Steps

1. Make sure Chrome is signed in to instagram.com, then run:

   ```bash
   python3 scripts/import-chrome-cookies.py
   ```

   The script picks the Chrome profile that holds the Instagram session. On macOS the person approves one Keychain prompt for "Chrome Safe Storage". Use `--profile "Profile 2"` when several profiles are signed in and `--out` for another output path.

2. Check the session (two requests):

   ```bash
   go run ./cmd/instagram-whoami instagram-cookies.json
   ```

   It prints the signed-in account. `session check: instagram: ... session is not logged in` means the person must sign in to instagram.com again and rerun the script.

3. Load the file into a client and start with read calls:

   ```go
   raw, err := os.ReadFile("instagram-cookies.json")
   var cookies instagram.Cookies
   err = json.Unmarshal(raw, &cookies)
   client, err := instagram.New(cookies)
   user, err := client.GetProfile(ctx, "natgeo")
   ```

   `New` validates the session and paces every call after it. Keep the default gaps (4 seconds between reads, 12 seconds between writes) and check `client.RateLimit()` before long runs.

4. When a call returns `ErrRateLimited`, call `client.WaitForCooldown(ctx)` and continue. Stop after a second cooldown in a row.

## When the script cannot run

The script needs Chrome, Python 3 and the `openssl` command. On Linux it uses Chrome's fixed storage key; on Windows it uses DPAPI. If the person uses another browser or the decryption fails, export the `sessionid`, `csrftoken` and `ds_user_id` cookies from the browser's developer tools and write them as JSON:

```json
{"sessionid": "...", "csrftoken": "...", "ds_user_id": "..."}
```

Then run `go run ./cmd/instagram-whoami` on that file.
