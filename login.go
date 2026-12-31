package instagram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type LoginParams struct {
	Username string
	Password string

	SidecarURL string

	ProxyURL string

	VerificationCode string

	VerificationProvider func(ctx context.Context) (string, error)

	HTTPClient *http.Client
}

type LoginResult struct {
	Cookies  Cookies
	FinalURL string
}

type sidecarLoginRequest struct {
	Platform         string `json:"platform"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	VerificationCode string `json:"verificationCode,omitempty"`
	ProxyURL         string `json:"proxyUrl,omitempty"`
}

type sidecarLoginResponse struct {
	OK        bool              `json:"ok"`
	Challenge bool              `json:"challenge"`
	FinalURL  string            `json:"finalUrl"`
	Cookies   map[string]string `json:"cookies"`
	Hints     []string          `json:"hints"`
	Error     string            `json:"error"`
}

func Login(ctx context.Context, p LoginParams) (LoginResult, error) {
	if p.Username == "" || p.Password == "" {
		return LoginResult{}, fmt.Errorf("%w: username and password required", ErrInvalidAuth)
	}
	if p.SidecarURL == "" {
		return LoginResult{}, fmt.Errorf("%w: SidecarURL required for credential login", ErrInvalidAuth)
	}

	httpClient := p.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 120 * time.Second}
	}
	endpoint := strings.TrimRight(p.SidecarURL, "/") + "/login"

	out, err := callSidecar(ctx, httpClient, endpoint, sidecarLoginRequest{
		Platform:         "instagram",
		Username:         p.Username,
		Password:         p.Password,
		VerificationCode: p.VerificationCode,
		ProxyURL:         p.ProxyURL,
	})
	if err != nil {
		return LoginResult{}, err
	}

	if !out.OK && isChallenge(out) && p.VerificationCode == "" && p.VerificationProvider != nil {
		code, perr := p.VerificationProvider(ctx)
		if perr != nil {
			return LoginResult{}, fmt.Errorf("instagram login challenge: fetching code: %w", perr)
		}
		if code != "" {
			out, err = callSidecar(ctx, httpClient, endpoint, sidecarLoginRequest{
				Platform:         "instagram",
				Username:         p.Username,
				Password:         p.Password,
				VerificationCode: code,
				ProxyURL:         p.ProxyURL,
			})
			if err != nil {
				return LoginResult{}, err
			}
		}
	}

	if !out.OK {
		if isChallenge(out) {
			return LoginResult{}, fmt.Errorf("%w: Instagram requires an email/SMS verification code for this login", ErrChallengeRequired)
		}
		detail := out.Error
		if detail == "" && len(out.Hints) > 0 {
			detail = strings.Join(out.Hints, "; ")
		}
		if detail == "" {
			detail = "login failed"
		}
		return LoginResult{}, fmt.Errorf("%w: %s", ErrInvalidAuth, detail)
	}

	c := out.Cookies
	cookies := Cookies{
		SessionID: c["sessionid"],
		CSRFToken: c["csrftoken"],
		DSUserID:  c["ds_user_id"],
		Datr:      c["datr"],
		Mid:       c["mid"],
		IgDid:     c["ig_did"],
		Rur:       c["rur"],
		IgNrcb:    c["ig_nrcb"],
		PsL:       c["ps_l"],
		PsN:       c["ps_n"],
		Wd:        c["wd"],
	}
	if cookies.SessionID == "" || cookies.DSUserID == "" {
		return LoginResult{}, fmt.Errorf("%w: sidecar returned no session cookies", ErrInvalidAuth)
	}
	return LoginResult{Cookies: cookies, FinalURL: out.FinalURL}, nil
}

func callSidecar(ctx context.Context, httpClient *http.Client, endpoint string, body sidecarLoginRequest) (sidecarLoginResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return sidecarLoginResponse{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return sidecarLoginResponse{}, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := httpClient.Do(req)
	if err != nil {
		return sidecarLoginResponse{}, fmt.Errorf("social-login sidecar: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out sidecarLoginResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return sidecarLoginResponse{}, fmt.Errorf("social-login sidecar: bad response (status %d): %s", resp.StatusCode, truncate(string(raw), 200))
	}
	return out, nil
}

func isChallenge(out sidecarLoginResponse) bool {
	if out.Challenge {
		return true
	}
	for _, h := range out.Hints {
		if h == "verification_code_required" {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
