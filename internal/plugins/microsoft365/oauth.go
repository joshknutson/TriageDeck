package microsoft365

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultPublicClientID = "14d82eec-204b-4c2f-b7e8-296a70dab67e"
	DefaultTenantID       = "organizations"
	DefaultScopes         = "offline_access User.Read Tasks.Read"
	defaultAuthBaseURL    = "https://login.microsoftonline.com"
)

type TokenResponse struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ExpiresIn    int64     `json:"expires_in,omitempty"`
	ExpiresAt    time.Time `json:"-"`
}

type SignInStatus struct {
	Status          string     `json:"status"`
	UserCode        string     `json:"user_code,omitempty"`
	VerificationURI string     `json:"verification_uri,omitempty"`
	Message         string     `json:"message,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Error           string     `json:"error,omitempty"`
}

type deviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	Message         string `json:"message"`
	ExpiresIn       int64  `json:"expires_in"`
	Interval        int64  `json:"interval"`
}

type oauthError struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type signInState struct {
	status     SignInStatus
	deviceCode string
	tenantID   string
	clientID   string
	interval   time.Duration
	expiresAt  time.Time
	cancel     context.CancelFunc
}

func (p *Plugin) authBaseURL() string {
	if base := strings.TrimSpace(p.AuthBaseURL); base != "" {
		return strings.TrimRight(base, "/")
	}
	return defaultAuthBaseURL
}

func (p *Plugin) oauthClient() *http.Client {
	if p.HTTPClient != nil {
		return p.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (p *Plugin) StartSignIn(ctx context.Context, tenantID, clientID string, onComplete func(TokenResponse) error) (SignInStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	p.CancelSignIn()
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		tenantID = DefaultTenantID
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		clientID = DefaultPublicClientID
	}
	form := url.Values{
		"client_id": {clientID},
		"scope":     {DefaultScopes},
	}
	endpoint := fmt.Sprintf("%s/%s/oauth2/v2.0/devicecode", p.authBaseURL(), url.PathEscape(tenantID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return SignInStatus{}, fmt.Errorf("create Microsoft device-code request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.oauthClient().Do(req)
	if err != nil {
		return SignInStatus{}, fmt.Errorf("request Microsoft device code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return SignInStatus{}, readOAuthError(resp)
	}
	var code deviceCodeResponse
	if err := json.NewDecoder(resp.Body).Decode(&code); err != nil {
		return SignInStatus{}, fmt.Errorf("decode Microsoft device code: %w", err)
	}
	if code.DeviceCode == "" || code.UserCode == "" || code.VerificationURI == "" {
		return SignInStatus{}, errors.New("Microsoft returned an incomplete device code response")
	}
	if code.ExpiresIn <= 0 {
		return SignInStatus{}, errors.New("Microsoft returned an invalid device-code expiry")
	}
	if code.Interval <= 0 {
		code.Interval = 5
	}
	expires := time.Now().Add(time.Duration(code.ExpiresIn) * time.Second)
	pendingCtx, cancel := context.WithDeadline(context.Background(), expires)
	state := &signInState{
		status: SignInStatus{
			Status: "pending", UserCode: code.UserCode, VerificationURI: code.VerificationURI,
			Message: code.Message, ExpiresAt: &expires,
		},
		deviceCode: code.DeviceCode, tenantID: tenantID, clientID: clientID,
		interval: time.Duration(code.Interval) * time.Second, expiresAt: expires, cancel: cancel,
	}
	p.signInMu.Lock()
	if p.signIn != nil && p.signIn.cancel != nil {
		p.signIn.cancel()
	}
	p.signIn = state
	p.signInMu.Unlock()
	go p.pollDeviceCode(pendingCtx, state, onComplete)
	p.signInMu.Lock()
	status := cloneSignInStatus(state.status)
	p.signInMu.Unlock()
	return status, nil
}

func (p *Plugin) pollDeviceCode(ctx context.Context, state *signInState, onComplete func(TokenResponse) error) {
	for {
		p.signInMu.Lock()
		interval := state.interval
		p.signInMu.Unlock()
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			if time.Now().After(state.expiresAt) {
				p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in code expired. Start sign-in again."})
			}
			return
		case <-timer.C:
		}
		if !time.Now().Before(state.expiresAt) {
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in code expired. Start sign-in again."})
			return
		}

		form := url.Values{
			"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
			"client_id":   {state.clientID},
			"device_code": {state.deviceCode},
		}
		endpoint := fmt.Sprintf("%s/%s/oauth2/v2.0/token", p.authBaseURL(), url.PathEscape(state.tenantID))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
		if err != nil {
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Could not create Microsoft sign-in request."})
			return
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := p.oauthClient().Do(req)
		if err != nil {
			if ctx.Err() != nil {
				if !time.Now().Before(state.expiresAt) {
					p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in code expired. Start sign-in again."})
				}
				return
			}
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Could not reach Microsoft sign-in. Check your connection and try again."})
			return
		}
		if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
			var token TokenResponse
			err = json.NewDecoder(resp.Body).Decode(&token)
			resp.Body.Close()
			if err != nil {
				p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft returned an invalid token response."})
				return
			}
			if ctx.Err() != nil {
				return
			}
			if strings.TrimSpace(token.AccessToken) == "" {
				p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft returned no access token."})
				return
			}
			token.ExpiresAt = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
			if onComplete != nil {
				if err := onComplete(token); err != nil {
					p.finishSignIn(state, SignInStatus{Status: "error", Error: err.Error()})
					return
				}
			}
			p.finishSignIn(state, SignInStatus{Status: "complete", Message: "Connected to Microsoft."})
			return
		}
		var oauthErr oauthError
		_ = json.NewDecoder(resp.Body).Decode(&oauthErr)
		resp.Body.Close()
		switch oauthErr.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			p.signInMu.Lock()
			state.interval += 5 * time.Second
			p.signInMu.Unlock()
		case "expired_token":
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in code expired. Start sign-in again."})
			return
		case "authorization_declined":
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in was declined."})
			return
		default:
			message := strings.TrimSpace(oauthErr.ErrorDescription)
			if message == "" {
				message = "Microsoft sign-in failed. Try again."
			}
			p.finishSignIn(state, SignInStatus{Status: "error", Error: message})
			return
		}
	}
}

func (p *Plugin) finishSignIn(state *signInState, status SignInStatus) {
	p.signInMu.Lock()
	defer p.signInMu.Unlock()
	if p.signIn == state {
		state.status = status
		state.cancel = nil
	}
}

func (p *Plugin) GetSignInStatus() SignInStatus {
	p.signInMu.Lock()
	defer p.signInMu.Unlock()
	if p.signIn == nil {
		return SignInStatus{Status: "idle"}
	}
	return cloneSignInStatus(p.signIn.status)
}

func (p *Plugin) CancelSignIn() {
	p.signInMu.Lock()
	defer p.signInMu.Unlock()
	if p.signIn != nil && p.signIn.cancel != nil {
		p.signIn.cancel()
	}
	p.signIn = nil
}

func cloneSignInStatus(status SignInStatus) SignInStatus {
	if status.ExpiresAt != nil {
		expires := *status.ExpiresAt
		status.ExpiresAt = &expires
	}
	return status
}

func (p *Plugin) RefreshAccessToken(ctx context.Context, tenantID, clientID, refreshToken string) (TokenResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tenantID = strings.TrimSpace(tenantID)
	if tenantID == "" {
		tenantID = DefaultTenantID
	}
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		clientID = DefaultPublicClientID
	}
	form := url.Values{
		"client_id":     {clientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"scope":         {DefaultScopes},
	}
	endpoint := fmt.Sprintf("%s/%s/oauth2/v2.0/token", p.authBaseURL(), url.PathEscape(tenantID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("create Microsoft token refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.oauthClient().Do(req)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("refresh Microsoft access token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return TokenResponse{}, readOAuthError(resp)
	}
	var token TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		return TokenResponse{}, fmt.Errorf("decode Microsoft token refresh response: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return TokenResponse{}, errors.New("Microsoft returned no access token during refresh")
	}
	token.ExpiresAt = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return token, nil
}

func readOAuthError(resp *http.Response) error {
	var oauthErr oauthError
	if err := json.NewDecoder(resp.Body).Decode(&oauthErr); err == nil {
		message := strings.TrimSpace(oauthErr.ErrorDescription)
		if message == "" {
			message = strings.TrimSpace(oauthErr.Error)
		}
		if message != "" {
			return fmt.Errorf("Microsoft OAuth returned %s: %s", resp.Status, message)
		}
	}
	return fmt.Errorf("Microsoft OAuth returned %s", resp.Status)
}

func parseTokenExpiry(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	expiry, err := time.Parse(time.RFC3339, value)
	if err == nil {
		return expiry, true
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0), true
}

func shouldRefreshToken(accessToken, refreshToken, expiry string, now time.Time) bool {
	if strings.TrimSpace(refreshToken) == "" {
		return false
	}
	if strings.TrimSpace(accessToken) == "" {
		return true
	}
	expiresAt, ok := parseTokenExpiry(expiry)
	return ok && !expiresAt.After(now.Add(5*time.Minute))
}
