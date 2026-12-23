package microsoft365

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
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
	pkceSignInTimeout     = 5 * time.Minute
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
	AuthURL         string     `json:"auth_url,omitempty"`
	UserCode        string     `json:"user_code,omitempty"`
	VerificationURI string     `json:"verification_uri,omitempty"`
	Message         string     `json:"message,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	Error           string     `json:"error,omitempty"`
}

type oauthError struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type signInState struct {
	status       SignInStatus
	tenantID     string
	clientID     string
	redirectURI  string
	oauthState   string
	codeVerifier string
	expiresAt    time.Time
	cancel       context.CancelFunc
	server       *http.Server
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

func randomBase64URL(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func pkceCodeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// StartSignIn launches an Interactive Browser OAuth2 Authorization Code + PKCE
// sign-in flow on an ephemeral loopback callback listener (RFC 8252).
// This authenticates inside the user's managed browser and passes enterprise
// Entra ID Conditional Access policies that block Device Code flow.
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

	oauthState, err := randomBase64URL(24)
	if err != nil {
		return SignInStatus{}, fmt.Errorf("generate OAuth state: %w", err)
	}
	codeVerifier, err := randomBase64URL(32)
	if err != nil {
		return SignInStatus{}, fmt.Errorf("generate PKCE code verifier: %w", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return SignInStatus{}, fmt.Errorf("start local Microsoft OAuth callback listener: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://localhost:%d", port)

	params := url.Values{
		"client_id":             {clientID},
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"response_mode":         {"query"},
		"scope":                 {DefaultScopes},
		"state":                 {oauthState},
		"code_challenge":        {pkceCodeChallenge(codeVerifier)},
		"code_challenge_method": {"S256"},
		"prompt":                {"select_account"},
	}
	authURL := fmt.Sprintf("%s/%s/oauth2/v2.0/authorize?%s", p.authBaseURL(), url.PathEscape(tenantID), params.Encode())

	expires := time.Now().Add(pkceSignInTimeout)
	pendingCtx, cancel := context.WithDeadline(context.Background(), expires)

	state := &signInState{
		status: SignInStatus{
			Status:          "pending",
			AuthURL:         authURL,
			VerificationURI: authURL,
			Message:         "Complete Microsoft sign-in in your browser.",
			ExpiresAt:       &expires,
		},
		tenantID:     tenantID,
		clientID:     clientID,
		redirectURI:  redirectURI,
		oauthState:   oauthState,
		codeVerifier: codeVerifier,
		expiresAt:    expires,
		cancel:       cancel,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		p.handlePKCECallback(w, r, state, onComplete)
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	state.server = srv

	p.signInMu.Lock()
	if p.signIn != nil {
		p.shutdownSignInLocked(p.signIn)
	}
	p.signIn = state
	p.signInMu.Unlock()

	go func() {
		if serveErr := srv.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			p.finishSignIn(state, SignInStatus{Status: "error", Error: fmt.Sprintf("Local OAuth callback server failed: %v", serveErr)})
		}
	}()

	go func() {
		<-pendingCtx.Done()
		p.signInMu.Lock()
		stillPending := p.signIn == state && state.status.Status == "pending"
		p.signInMu.Unlock()
		if stillPending && !time.Now().Before(state.expiresAt) {
			p.finishSignIn(state, SignInStatus{Status: "error", Error: "Microsoft sign-in timed out. Start sign-in again."})
		}
		_ = srv.Close()
	}()

	p.signInMu.Lock()
	status := cloneSignInStatus(state.status)
	p.signInMu.Unlock()
	return status, nil
}

func (p *Plugin) handlePKCECallback(w http.ResponseWriter, r *http.Request, state *signInState, onComplete func(TokenResponse) error) {
	q := r.URL.Query()
	if errCode := strings.TrimSpace(q.Get("error")); errCode != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		msg := errCode
		if desc != "" {
			msg = desc
		}
		p.finishSignIn(state, SignInStatus{Status: "error", Error: msg})
		writeCallbackHTML(w, http.StatusBadRequest, "Microsoft Sign-In Failed", msg)
		go p.closeCallbackServer(state)
		return
	}

	if strings.TrimSpace(q.Get("state")) != state.oauthState {
		msg := "Microsoft sign-in state mismatch. Please start sign-in again from TriageDeck."
		p.finishSignIn(state, SignInStatus{Status: "error", Error: msg})
		writeCallbackHTML(w, http.StatusBadRequest, "Microsoft Sign-In Failed", msg)
		go p.closeCallbackServer(state)
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		msg := "Microsoft did not return an authorization code."
		p.finishSignIn(state, SignInStatus{Status: "error", Error: msg})
		writeCallbackHTML(w, http.StatusBadRequest, "Microsoft Sign-In Failed", msg)
		go p.closeCallbackServer(state)
		return
	}

	token, err := p.exchangeAuthCode(r.Context(), state, code)
	if err != nil {
		p.finishSignIn(state, SignInStatus{Status: "error", Error: err.Error()})
		writeCallbackHTML(w, http.StatusBadGateway, "Microsoft Sign-In Failed", err.Error())
		go p.closeCallbackServer(state)
		return
	}

	if onComplete != nil {
		if err := onComplete(token); err != nil {
			p.finishSignIn(state, SignInStatus{Status: "error", Error: err.Error()})
			writeCallbackHTML(w, http.StatusInternalServerError, "Could Not Save Microsoft Token", err.Error())
			go p.closeCallbackServer(state)
			return
		}
	}

	p.finishSignIn(state, SignInStatus{Status: "complete", Message: "Connected to Microsoft 365."})
	writeCallbackHTML(w, http.StatusOK, "Connected to TriageDeck", "Microsoft 365 sign-in succeeded. You can close this tab and return to TriageDeck.")
	go p.closeCallbackServer(state)
}

func (p *Plugin) exchangeAuthCode(ctx context.Context, state *signInState, code string) (TokenResponse, error) {
	form := url.Values{
		"client_id":     {state.clientID},
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {state.redirectURI},
		"code_verifier": {state.codeVerifier},
		"scope":         {DefaultScopes},
	}
	endpoint := fmt.Sprintf("%s/%s/oauth2/v2.0/token", p.authBaseURL(), url.PathEscape(state.tenantID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, fmt.Errorf("create Microsoft token exchange request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.oauthClient().Do(req)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("exchange Microsoft authorization code: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return TokenResponse{}, readOAuthError(resp)
	}
	var token TokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&token); err != nil {
		return TokenResponse{}, fmt.Errorf("decode Microsoft token response: %w", err)
	}
	if strings.TrimSpace(token.AccessToken) == "" {
		return TokenResponse{}, errors.New("Microsoft returned no access token")
	}
	token.ExpiresAt = time.Now().Add(time.Duration(token.ExpiresIn) * time.Second)
	return token, nil
}

func (p *Plugin) closeCallbackServer(state *signInState) {
	time.Sleep(150 * time.Millisecond)
	p.signInMu.Lock()
	srv := state.server
	cancel := state.cancel
	state.server = nil
	state.cancel = nil
	p.signInMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if srv != nil {
		_ = srv.Close()
	}
}

func writeCallbackHTML(w http.ResponseWriter, statusCode int, heading, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(statusCode)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>%s - TriageDeck</title><style>body{font-family:system-ui,-apple-system,sans-serif;background:#0f172a;color:#f8fafc;display:grid;place-items:center;min-height:100vh;margin:0;padding:24px}main{max-width:460px;background:#1e293b;border:1px solid #334155;border-radius:12px;padding:28px;text-align:center}h1{margin:0 0 10px;font-size:20px}p{margin:0;color:#cbd5e1;line-height:1.5}</style></head><body><main><h1>%s</h1><p>%s</p></main></body></html>`,
		html.EscapeString(heading), html.EscapeString(heading), html.EscapeString(detail))
}

func (p *Plugin) finishSignIn(state *signInState, status SignInStatus) {
	p.signInMu.Lock()
	defer p.signInMu.Unlock()
	if p.signIn == state {
		state.status = status
	}
}

func (p *Plugin) shutdownSignInLocked(state *signInState) {
	if state == nil {
		return
	}
	if state.cancel != nil {
		state.cancel()
		state.cancel = nil
	}
	if state.server != nil {
		_ = state.server.Close()
		state.server = nil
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
	if p.signIn != nil {
		p.shutdownSignInLocked(p.signIn)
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

func decodeJWTScopes(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Scope string `json:"scp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	return strings.TrimSpace(claims.Scope)
}
