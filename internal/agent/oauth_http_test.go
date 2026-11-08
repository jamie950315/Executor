package agent

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jamie950315/executor/internal/oauth"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func TestRegistrationRejectsTrailingDataBeforePersisting(t *testing.T) {
	for _, suffix := range []string{` {}`, ` garbage`, strings.Repeat(" ", 64<<10)} {
		core := testOAuthCore(t)
		statePath := filepath.Join(t.TempDir(), "oauth-state.json")
		h := NewOAuthHandler(core, "https://executor.example.com", nil, WithOAuthStatePath(statePath))
		body := `{"redirect_uris":["http://127.0.0.1/callback"]}` + suffix
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body)))
		if res.Code != http.StatusBadRequest {
			t.Errorf("trailing data accepted: status %d", res.Code)
		}
		if _, err := os.Stat(statePath); !os.IsNotExist(err) {
			t.Errorf("invalid registration persisted state: %v", err)
		}
	}
}

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOAuthHTTPMetadataRegistrationAuthorizationAndToken(t *testing.T) {
	testOAuthHTTPFlow(t, "", "ChatGPT", "https://chatgpt.com/connector/oauth/test")
}

func TestOAuthHTTPAliasRegistrationAuthorizationAndToken(t *testing.T) {
	testOAuthHTTPFlow(t, "https://tunnel.example.test/v1/mcp/tunnel_test", "ChatGPT", "https://chatgpt.com/connector/oauth/test")
}

func TestOAuthHTTPClaudeRegistrationAuthorizationAndToken(t *testing.T) {
	testOAuthHTTPFlow(t, "", "Claude", "https://claude.ai/api/mcp/auth_callback")
}

func TestGeminiOAuthFlow(t *testing.T) {
	callbacks := []string{}
	for _, kind := range []string{"r", "a"} {
		for _, host := range []string{"oauth-redirect.googleusercontent.com", "oauth-redirect-sandbox.googleusercontent.com", "oauth-redirect-test.googleusercontent.com"} {
			callbacks = append(callbacks, "https://"+host+"/"+kind+"/user_bound_custom-mcp-111762142938447052721-executor_0ruka_dev")
		}
	}
	for _, callback := range callbacks {
		if !trustedDCRRedirect(callback) {
			t.Errorf("rejected %s", callback)
		}
	}
	for _, callback := range []string{strings.Replace(callbacks[0], "111762142938447052721", "111762142938447052722", 1), callbacks[0] + "x", callbacks[0] + "?x=1", callbacks[0] + "#x", strings.Replace(callbacks[0], ".com/", ".com:443/", 1), strings.Replace(callbacks[0], "oauth-redirect.", "other.", 1), strings.Replace(callbacks[0], "/r/", "/b/", 1)} {
		if trustedDCRRedirect(callback) {
			t.Errorf("accepted %s", callback)
		}
	}
	core := testOAuthCore(t)
	path := filepath.Join(t.TempDir(), "state")
	h := NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true }, WithOAuthStatePath(path))
	body, _ := json.Marshal(map[string]any{"client_name": "Google", "redirect_uris": callbacks, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "client_secret_post"})
	reg := httptest.NewRecorder()
	h.ServeHTTP(reg, httptest.NewRequest("POST", "/oauth/register", strings.NewReader(string(body))))
	if reg.Code != 201 {
		t.Fatalf("register status=%d body=%s", reg.Code, reg.Body.String())
	}
	var client struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(reg.Body.Bytes(), &client); err != nil || client.ClientSecret == "" {
		t.Fatal("missing issued secret")
	}
	state, _ := os.ReadFile(path)
	if strings.Contains(string(state), client.ClientSecret) {
		t.Fatal("secret persisted in plaintext")
	}
	verifier := strings.Repeat("v", 48)
	sum := sha256.Sum256([]byte(verifier))
	v := url.Values{"response_type": {"code"}, "client_id": {client.ClientID}, "redirect_uri": {callbacks[0]}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest("GET", "/oauth/authorize?"+v.Encode(), nil))
	if page.Code != 200 || !strings.Contains(page.Header().Get("Content-Security-Policy"), "form-action 'self' https://oauth-redirect.googleusercontent.com;") {
		t.Fatalf("page status=%d CSP=%s", page.Code, page.Header().Get("Content-Security-Policy"))
	}
	v.Set("recovery_key", "key")
	req := httptest.NewRequest("POST", "/oauth/authorize", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	auth := httptest.NewRecorder()
	h.ServeHTTP(auth, req)
	if auth.Code != 303 {
		t.Fatalf("authorize %d %s", auth.Code, auth.Body.String())
	}
	redirect, _ := url.Parse(auth.Header().Get("Location"))
	token := url.Values{"grant_type": {"authorization_code"}, "client_id": {client.ClientID}, "client_secret": {client.ClientSecret}, "code": {redirect.Query().Get("code")}, "redirect_uri": {callbacks[0]}, "code_verifier": {verifier}}
	call := func(v url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		return res
	}
	token.Set("client_secret", "wrong")
	if res := call(token); res.Code != 401 {
		t.Fatalf("bad secret status=%d", res.Code)
	}
	token.Set("client_secret", client.ClientSecret)
	res := call(token)
	if res.Code != 200 {
		t.Fatalf("token status=%d body=%s", res.Code, res.Body.String())
	}
	var tokens oauth.TokenSet
	json.Unmarshal(res.Body.Bytes(), &tokens)
	if _, err := core.VerifyAccessToken(tokens.AccessToken, oauth.VerifyOptions{Audience: "https://executor.example.com", Scope: "executor.full"}); err != nil {
		t.Fatal(err)
	}
	restored := testOAuthCore(t)
	if err := restored.LoadState(path); err != nil {
		t.Fatal(err)
	}
	h = NewOAuthHandler(restored, "https://executor.example.com", nil, WithOAuthStatePath(path))
	res = call(url.Values{"grant_type": {"refresh_token"}, "client_id": {client.ClientID}, "client_secret": {client.ClientSecret}, "refresh_token": {tokens.RefreshToken}})
	if res.Code != 200 {
		t.Fatalf("refresh status=%d body=%s", res.Code, res.Body.String())
	}
}

func testOAuthHTTPFlow(t *testing.T, transportResource, clientName, callback string) {
	t.Helper()
	core := testOAuthCore(t)
	statePath := filepath.Join(t.TempDir(), "oauth-state.json")
	h := NewOAuthHandler(core, "https://executor.example.com", func(key string) bool { return key == "recovery-key" }, WithOAuthStatePath(statePath), WithOAuthResourceAliases([]string{transportResource}))
	if transportResource != "" {
		server := httptest.NewServer(h)
		defer server.Close()
		client := server.Client()
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			request, err := http.NewRequest(r.Method, server.URL+r.URL.RequestURI(), r.Body)
			if err != nil {
				t.Fatal(err)
			}
			request.Header = r.Header.Clone()
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			for key, values := range response.Header {
				w.Header()[key] = values
			}
			w.WriteHeader(response.StatusCode)
			if _, err := io.Copy(w, response.Body); err != nil {
				t.Fatal(err)
			}
		})
	}

	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("metadata %s status=%d content-type=%q body=%q", path, res.Code, res.Header().Get("Content-Type"), res.Body.String())
		}
		if path == "/.well-known/oauth-authorization-server" {
			var metadata map[string]any
			if err := json.Unmarshal(res.Body.Bytes(), &metadata); err != nil {
				t.Fatalf("decode authorization metadata: %v", err)
			}
			if _, advertised := metadata["client_id_metadata_document_supported"]; advertised {
				t.Fatalf("CIMD must be omitted while ChatGPT uses the DCR compatibility path: %#v", metadata)
			}
			if metadata["registration_endpoint"] == "" {
				t.Fatalf("DCR registration endpoint missing: %#v", metadata)
			}
		}
	}

	registrationBody, err := json.Marshal(oauth.DynamicClientRegistrationRequest{
		ClientName: clientName, RedirectURIs: []string{callback}, Scopes: []string{"executor.full"},
	})
	if err != nil {
		t.Fatal(err)
	}
	registrationRes := httptest.NewRecorder()
	registrationReq := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(string(registrationBody)))
	registrationReq.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(registrationRes, registrationReq)
	if registrationRes.Code != http.StatusCreated {
		t.Fatalf("registration status=%d body=%q", registrationRes.Code, registrationRes.Body.String())
	}
	var client oauth.ClientRegistration
	if err := json.Unmarshal(registrationRes.Body.Bytes(), &client); err != nil || client.ClientID == "" {
		t.Fatalf("registration=%#v err=%v", client, err)
	}

	verifier := strings.Repeat("v", 48)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {client.ClientID},
		"redirect_uri":          {client.RedirectURIs[0]},
		"scope":                 {"executor.full"},
		"state":                 {"chatgpt-state"},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}
	authorizePage := httptest.NewRecorder()
	values.Set("resource", transportResource)
	h.ServeHTTP(authorizePage, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+values.Encode(), nil))
	if authorizePage.Code != http.StatusOK || !strings.Contains(authorizePage.Body.String(), clientName) || !strings.Contains(authorizePage.Body.String(), client.RedirectURIs[0]) {
		t.Fatalf("authorize page status=%d body=%q", authorizePage.Code, authorizePage.Body.String())
	}
	callbackURL, err := url.Parse(callback)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(authorizePage.Header().Get("Content-Security-Policy"), "form-action 'self' "+callbackURL.Scheme+"://"+callbackURL.Host+";") {
		t.Fatal("authorization CSP must allow the validated callback origin after POST redirect")
	}

	values.Set("recovery_key", "wrong")
	deniedReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(values.Encode()))
	deniedReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	denied := httptest.NewRecorder()
	h.ServeHTTP(denied, deniedReq)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("wrong recovery status=%d", denied.Code)
	}

	values.Set("recovery_key", "recovery-key")
	authorizeReq := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(values.Encode()))
	authorizeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	authorized := httptest.NewRecorder()
	h.ServeHTTP(authorized, authorizeReq)
	if authorized.Code != http.StatusSeeOther {
		t.Fatalf("authorize status=%d body=%q", authorized.Code, authorized.Body.String())
	}
	redirect, err := url.Parse(authorized.Header().Get("Location"))
	if err != nil || redirect.Query().Get("state") != "chatgpt-state" || redirect.Query().Get("code") == "" {
		t.Fatalf("redirect=%q err=%v", authorized.Header().Get("Location"), err)
	}

	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {client.ClientID},
		"code":          {redirect.Query().Get("code")},
		"redirect_uri":  {client.RedirectURIs[0]},
		"code_verifier": {verifier},
	}
	tokenForm.Set("resource", transportResource)
	if transportResource != "" {
		// Reject a different tunnel before consuming the one-time code.
		tokenForm.Set("resource", transportResource+"-other")
		badRequest := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
		badRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		badResponse := httptest.NewRecorder()
		h.ServeHTTP(badResponse, badRequest)
		if badResponse.Code != http.StatusBadRequest || !strings.Contains(badResponse.Body.String(), "invalid_target") {
			t.Fatalf("wrong alias token exchange status=%d", badResponse.Code)
		}
		tokenForm.Set("resource", transportResource)
	}
	tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRes := httptest.NewRecorder()
	h.ServeHTTP(tokenRes, tokenReq)
	if tokenRes.Code != http.StatusOK {
		t.Fatalf("token status=%d body=%q", tokenRes.Code, tokenRes.Body.String())
	}
	var tokens oauth.TokenSet
	if err := json.Unmarshal(tokenRes.Body.Bytes(), &tokens); err != nil || tokens.AccessToken == "" || tokens.RefreshToken == "" {
		t.Fatalf("tokens=%#v err=%v", tokens, err)
	}
	if _, err := core.VerifyAccessToken(tokens.AccessToken, oauth.VerifyOptions{Audience: "https://executor.example.com", Scope: "executor.full"}); err != nil {
		t.Fatalf("VerifyAccessToken: %v", err)
	}
	info, err := os.Stat(statePath)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("OAuth state mode = %v, err=%v", info, err)
	}
	restarted := testOAuthCore(t)
	if err := restarted.LoadState(statePath); err != nil {
		t.Fatalf("LoadState after HTTP mutations: %v", err)
	}
	if _, err := restarted.Refresh(oauth.TokenRefreshRequest{
		ClientID: client.ClientID, RefreshToken: tokens.RefreshToken, Scopes: []string{"executor.full"},
	}); err != nil {
		t.Fatalf("refresh after restart: %v", err)
	}
}

func TestOAuthAuthorizationMetadataAdvertisesChatGPTPrivateKeyJWT(t *testing.T) {
	h := NewOAuthHandler(testOAuthCore(t), "https://executor.example.com", func(string) bool { return true })
	response := httptest.NewRecorder()
	h.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))

	var metadata struct {
		Methods []string `json:"token_endpoint_auth_methods_supported"`
		Algs    []string `json:"token_endpoint_auth_signing_alg_values_supported"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &metadata); err != nil {
		t.Fatalf("decode authorization metadata: %v", err)
	}
	if !containsString(metadata.Methods, "private_key_jwt") {
		t.Fatalf("token endpoint methods = %v, want private_key_jwt", metadata.Methods)
	}
	if !containsString(metadata.Algs, "RS256") {
		t.Fatalf("token endpoint signing algorithms = %v, want RS256", metadata.Algs)
	}
}

func TestOAuthAuthorizePageUsesMobileReliableSubmitControl(t *testing.T) {
	core := testOAuthCore(t)
	client, err := core.RegisterClient(oauth.DynamicClientRegistrationRequest{
		ClientName:   "ChatGPT",
		RedirectURIs: []string{"https://chatgpt.com/connector/oauth/test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	values := testAuthorizeValues(client.ClientID, client.RedirectURIs[0])
	response := httptest.NewRecorder()
	NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true }).ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+values.Encode(), nil),
	)

	body := response.Body.String()
	if !strings.Contains(body, `<input id="authorize-submit" class="authorize-submit" type="submit" value="Authorize full control">`) {
		t.Fatalf("authorize page does not use a native submit input: %s", body)
	}
	if !strings.Contains(body, `addEventListener("pointerup"`) || !strings.Contains(body, `requestSubmit`) {
		t.Fatalf("authorize page has no touch activation fallback for mobile Safari: %s", body)
	}
	if !strings.Contains(body, `event.pointerType!=="touch"&&event.button!==0`) {
		t.Fatalf("authorize page pointer fallback does not reject non-primary mouse buttons: %s", body)
	}
	scriptStart := strings.Index(body, "<script>")
	scriptEnd := strings.Index(body, "</script>")
	if scriptStart < 0 || scriptEnd <= scriptStart {
		t.Fatalf("authorize page script missing: %s", body)
	}
	script := body[scriptStart+len("<script>") : scriptEnd]
	sum := sha256.Sum256([]byte(script))
	wantSource := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if policy := response.Header().Get("Content-Security-Policy"); !strings.Contains(policy, wantSource) {
		t.Fatalf("authorize page script is not protected by its exact CSP hash: %q, want %q", policy, wantSource)
	}
}

func TestOAuthHTTPAcceptsChatGPTPrivateKeyJWTWithoutSeparateClientID(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	clientID := "https://chatgpt.com/oauth/test/client.json"
	redirectURI := "https://chatgpt.com/connector/oauth/test"
	jwksURI := "https://chatgpt.com/oauth/jwks.json"
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		var body string
		switch request.URL.String() {
		case clientID:
			body = `{"client_id":"` + clientID + `","client_name":"ChatGPT","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"private_key_jwt","token_endpoint_auth_methods_supported":["none","private_key_jwt"],"token_endpoint_auth_signing_alg":"RS256","jwks_uri":"` + jwksURI + `"}`
		case jwksURI:
			body = testRSAJWKS(&privateKey.PublicKey, "chatgpt-test-key")
		default:
			t.Fatalf("unexpected outbound OAuth request: %s", request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})}
	core := testOAuthCore(t)
	h := NewOAuthHandler(core, "https://executor.example.com", func(key string) bool { return key == "recovery-key" }, WithCIMDHTTPClient(client))
	values := testAuthorizeValues(clientID, redirectURI)

	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+values.Encode(), nil))
	if page.Code != http.StatusOK {
		t.Fatalf("authorize page status=%d body=%q", page.Code, page.Body.String())
	}
	values.Set("recovery_key", "recovery-key")
	authorized := httptest.NewRecorder()
	authorizeRequest := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(values.Encode()))
	authorizeRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	h.ServeHTTP(authorized, authorizeRequest)
	location, err := url.Parse(authorized.Header().Get("Location"))
	if err != nil || location.Query().Get("code") == "" {
		t.Fatalf("authorize location=%q err=%v", authorized.Header().Get("Location"), err)
	}

	assertion := testPrivateKeyJWT(t, privateKey, "chatgpt-test-key", clientID, "https://executor.example.com/oauth/token", time.Now())
	tokenForm := url.Values{
		"grant_type":            {"authorization_code"},
		"code":                  {location.Query().Get("code")},
		"redirect_uri":          {redirectURI},
		"code_verifier":         {strings.Repeat("v", 48)},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
		"client_assertion":      {assertion},
	}
	tokenRequest := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(tokenForm.Encode()))
	tokenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenResponse := httptest.NewRecorder()
	h.ServeHTTP(tokenResponse, tokenRequest)
	if tokenResponse.Code != http.StatusOK {
		t.Fatalf("private_key_jwt token status=%d body=%q", tokenResponse.Code, tokenResponse.Body.String())
	}
}

func testAuthorizeValues(clientID, redirectURI string) url.Values {
	verifier := strings.Repeat("v", 48)
	sum := sha256.Sum256([]byte(verifier))
	return url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"executor.full"},
		"state":                 {"chatgpt-state"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"resource":              {"https://executor.example.com"},
	}
}

func testRSAJWKS(publicKey *rsa.PublicKey, keyID string) string {
	exponent := make([]byte, 4)
	exponent[0] = byte(publicKey.E >> 24)
	exponent[1] = byte(publicKey.E >> 16)
	exponent[2] = byte(publicKey.E >> 8)
	exponent[3] = byte(publicKey.E)
	for len(exponent) > 1 && exponent[0] == 0 {
		exponent = exponent[1:]
	}
	payload, _ := json.Marshal(map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": keyID,
		"n": base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(exponent),
	}}})
	return string(payload)
}

func testPrivateKeyJWT(t *testing.T, privateKey *rsa.PrivateKey, keyID, clientID, audience string, now time.Time) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": keyID, "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{
		"iss": clientID, "sub": clientID, "aud": audience,
		"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "jti": "assertion-" + strconv.FormatInt(now.UnixNano(), 10),
	})
	message := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(message))
	signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return message + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func TestOAuthHTTPRejectsDCRRedirectOutsideTrustedCallbacks(t *testing.T) {
	core := testOAuthCore(t)
	h := NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true })
	request := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(`{"client_name":"ChatGPT","redirect_uris":["https://attacker.example/callback"]}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("untrusted redirect status=%d body=%q", response.Code, response.Body.String())
	}
}

func TestOAuthHTTPRejectsNoncanonicalClaudeCallbacks(t *testing.T) {
	for _, callback := range []string{
		"http://claude.ai/api/mcp/auth_callback",
		"https://claude.ai/other",
		"https://claude.ai/api/mcp/auth_callback?next=https://attacker.example",
		"https://claude.ai/api/mcp/auth_callback#fragment",
		"https://claude.ai:444/api/mcp/auth_callback",
		"https://subdomain.claude.ai/api/mcp/auth_callback",
		"https://claude.ai.attacker.example/api/mcp/auth_callback",
		"https://user@claude.ai/api/mcp/auth_callback",
	} {
		t.Run(callback, func(t *testing.T) {
			statePath := filepath.Join(t.TempDir(), "oauth-state.json")
			h := NewOAuthHandler(testOAuthCore(t), "https://executor.example.com", nil, WithOAuthStatePath(statePath))
			body, err := json.Marshal(oauth.DynamicClientRegistrationRequest{ClientName: "Claude", RedirectURIs: []string{callback}})
			if err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			h.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(string(body))))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("noncanonical callback status=%d", response.Code)
			}
			if _, err := os.Stat(statePath); !os.IsNotExist(err) {
				t.Fatalf("untrusted callback persisted OAuth state: %v", err)
			}
		})
	}
}

func TestOAuthHTTPAcceptsStandardDynamicClientRegistrationMetadata(t *testing.T) {
	core := testOAuthCore(t)
	h := NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true })
	body := `{
		"client_name":"ChatGPT",
		"redirect_uris":["https://chatgpt.com/connector/oauth/executor"],
		"scope":"executor.full executor.desktop",
		"token_endpoint_auth_method":"none",
		"grant_types":["authorization_code","refresh_token"],
		"response_types":["code"],
		"software_id":"chatgpt"
	}`
	request := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("standard DCR status=%d body=%q", response.Code, response.Body.String())
	}
	var registration oauth.ClientRegistration
	if err := json.Unmarshal(response.Body.Bytes(), &registration); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(registration.Scopes, " "), "executor.full executor.desktop"; got != want {
		t.Fatalf("registered scopes = %q, want %q", got, want)
	}
}

func TestOAuthHTTPResolvesChatGPTClientMetadataDocument(t *testing.T) {
	core := testOAuthCore(t)
	clientID := "https://chatgpt.com/oauth/executor/client.json"
	callback := "https://chatgpt.com/connector/oauth/executor"
	httpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != clientID {
			t.Fatalf("CIMD request URL = %q", r.URL.String())
		}
		body := `{"client_name":"ChatGPT","redirect_uris":["` + callback + `"],"scope":"executor.full","token_endpoint_auth_methods_supported":["none","private_key_jwt"]}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	h := NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true }, WithCIMDHTTPClient(httpClient))
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {callback},
		"scope":                 {"executor.full"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+values.Encode(), nil))
	if res.Code != http.StatusOK {
		t.Fatalf("authorize status=%d body=%q", res.Code, res.Body.String())
	}
	if err := core.ValidateClient(oauth.ClientValidationRequest{ClientID: clientID, RedirectURI: callback}); err != nil {
		t.Fatalf("CIMD client was not registered: %v", err)
	}
}

func TestOAuthHTTPRejectsUntrustedClientMetadataHost(t *testing.T) {
	core := testOAuthCore(t)
	h := NewOAuthHandler(core, "https://executor.example.com", func(string) bool { return true })
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {"https://127.0.0.1/client.json"},
		"redirect_uri":          {"https://chatgpt.com/connector/oauth/test"},
		"code_challenge":        {strings.Repeat("a", 43)},
		"code_challenge_method": {"S256"},
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+values.Encode(), nil))
	if res.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", res.Code)
	}
}

func testOAuthCore(t *testing.T) *oauth.Core {
	t.Helper()
	core, err := oauth.NewCore(oauth.Config{
		Issuer:               "https://executor.example.com",
		Resource:             "https://executor.example.com",
		Audience:             "https://executor.example.com",
		AuthorizationPath:    "/oauth/authorize",
		TokenPath:            "/oauth/token",
		RegistrationPath:     "/oauth/register",
		AccessTokenTTL:       5 * time.Minute,
		AuthorizationCodeTTL: time.Minute,
		RefreshTokenTTL:      24 * time.Hour,
		SigningKey:           []byte("01234567890123456789012345678901"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return core
}
