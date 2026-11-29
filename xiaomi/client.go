package xiaomi

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	accountBaseURL  = "https://account.xiaomi.com"
	serviceLoginURL = accountBaseURL + "/pass/serviceLogin"
)

// ErrReauthRequired means the passToken/user_id pair can no longer be used.
// The caller must obtain new credentials; retrying the same values will not
// help.
var ErrReauthRequired = errors.New("Xiaomi reauthentication required")

// AuthError reports a rejected or missing Xiaomi authentication state.
// ReauthRequired means the stored passToken/user ID pair must be replaced.
type AuthError struct {
	Code           string
	Message        string
	ReauthRequired bool
}

func (e *AuthError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Xiaomi auth failed (code %s): %s", e.Code, e.Message)
	}
	return "Xiaomi auth failed: " + e.Message
}

func (e *AuthError) Unwrap() error {
	if e.ReauthRequired {
		return ErrReauthRequired
	}
	return nil
}

// APIError reports a non-zero Xiaomi cloud API response.
type APIError struct {
	API     string
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Xiaomi API %s failed (code %s): %s", e.API, e.Code, e.Message)
}

// NetworkError reports a transport failure while talking to Xiaomi.
type NetworkError struct {
	Operation string
	Err       error
}

func (e *NetworkError) Error() string {
	return fmt.Sprintf("Xiaomi network error during %s: %v", e.Operation, e.Err)
}

func (e *NetworkError) Unwrap() error { return e.Err }

// Option customizes a Client during construction.
type Option func(*Client)

// WithHTTPClient supplies the HTTP client used for Xiaomi requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithDebug enables Xiaomi request diagnostics.
func WithDebug(debug bool) Option {
	return func(c *Client) { c.debug = debug }
}

// WithTimeout sets the HTTP timeout for Xiaomi requests.
func WithTimeout(timeout time.Duration) Option {
	return func(c *Client) {
		if timeout > 0 {
			c.timeout = timeout
			if c.httpClient != nil {
				c.httpClient.Timeout = timeout
			}
		}
	}
}

// Client is a concurrency-safe Xiaomi Cloud client. A service token is minted
// from the passToken on demand and refreshed automatically after an auth error.
type Client struct {
	passToken string
	deviceID  string
	userAgent string

	httpClient *http.Client
	debug      bool
	initErr    error
	timeout    time.Duration

	mu             sync.Mutex
	userID         string
	region         string
	serviceToken   string
	ssecurity      string
	reauthRequired bool
}

// NewClient constructs a Xiaomi client. PassToken and UserID may be empty;
// Authenticate will then report ErrReauthRequired until SetCredentials is used.
func NewClient(config Config, opts ...Option) *Client {
	deviceID, err := randomString(16)
	if err != nil {
		deviceID = "ABCDEFGHIJKLMNOP"
	}
	c := &Client{
		passToken:      config.PassToken,
		deviceID:       deviceID,
		userAgent:      fmt.Sprintf(DefaultUserAgentTemplate, deviceID),
		userID:         config.UserID,
		timeout:        30 * time.Second,
		reauthRequired: config.PassToken == "" || config.UserID == "",
	}
	for _, opt := range opts {
		opt(c)
	}
	if c.httpClient == nil {
		jar, _ := cookiejar.New(nil)
		c.httpClient = &http.Client{
			Timeout: c.timeout,
			Jar:     jar,
		}
	} else if c.httpClient.Jar == nil {
		jar, _ := cookiejar.New(nil)
		c.httpClient.Jar = jar
	}
	return c
}

// ReauthRequired reports whether the passToken/user ID pair was rejected or is
// missing. Callers should present a credential form instead of retrying.
func (c *Client) ReauthRequired() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reauthRequired
}

// Authenticate ensures the client has a valid service token, logging in with
// the passToken if necessary.
func (c *Client) Authenticate(ctx context.Context) error {
	if c.initErr != nil {
		return c.initErr
	}
	passToken, userID, reauth := c.credentials()
	if reauth {
		return &AuthError{
			Message:        "Xiaomi credentials need to be refreshed",
			ReauthRequired: true,
		}
	}
	tokens := c.tokens()
	if tokens.serviceToken != "" && tokens.ssecurity != "" {
		return nil
	}
	if passToken == "" || userID == "" {
		c.markReauthRequired()
		return &AuthError{
			Message:        "pass_token and user_id are required",
			ReauthRequired: true,
		}
	}
	return c.Login(ctx)
}

// SetCredentials replaces the passToken/user_id pair and clears the current
// service token. Call this after the user pastes new credentials.
func (c *Client) SetCredentials(passToken, userID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passToken = strings.TrimSpace(passToken)
	c.userID = strings.TrimSpace(userID)
	c.serviceToken = ""
	c.ssecurity = ""
	c.reauthRequired = false
}

func (c *Client) credentials() (passToken, userID string, reauth bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.passToken, c.userID, c.reauthRequired
}

func (c *Client) canRefresh() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.passToken != "" && c.userID != "" && !c.reauthRequired
}

func (c *Client) markReauthRequired() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.serviceToken = ""
	c.ssecurity = ""
	c.reauthRequired = true
}

type tokenSet struct {
	userID       string
	serviceToken string
	ssecurity    string
}

func (c *Client) tokens() tokenSet {
	c.mu.Lock()
	defer c.mu.Unlock()
	return tokenSet{
		userID:       c.userID,
		serviceToken: c.serviceToken,
		ssecurity:    c.ssecurity,
	}
}

type accountResponse struct {
	Code        flexString `json:"code"`
	Description string     `json:"description"`
	Tips        string     `json:"tips"`
	Message     string     `json:"message"`
	UserID      flexString `json:"userId"`
	CUserID     flexString `json:"cUserId"`
	Ssecurity   string     `json:"ssecurity"`
	Location    string     `json:"location"`
	Nonce       flexString `json:"nonce"`
}

// Login exchanges the passToken for a fresh ssecurity/serviceToken pair.
func (c *Client) Login(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.passToken == "" || c.userID == "" {
		c.reauthRequired = true
		return &AuthError{
			Message:        "pass_token and user_id are required for login",
			ReauthRequired: true,
		}
	}

	// Start from a clean jar so a stale serviceToken cannot be reused after
	// the browser passToken has been replaced.
	if jar, err := cookiejar.New(nil); err == nil {
		c.httpClient.Jar = jar
	}

	accountURL, err := url.Parse(accountBaseURL)
	if err != nil {
		return err
	}
	c.setCookies(accountURL, map[string]string{
		"sdkVersion": "3.8.6",
		"deviceId":   c.deviceID,
		"userId":     c.userID,
		"passToken":  c.passToken,
	})

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, serviceLoginURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", c.userAgent)
	request.URL.RawQuery = url.Values{"sid": {"xiaomiio"}, "_json": {"true"}}.Encode()

	response, err := c.httpClient.Do(request)
	if err != nil {
		return &NetworkError{Operation: "serviceLogin", Err: err}
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return &NetworkError{Operation: "read serviceLogin", Err: err}
	}
	if response.StatusCode != http.StatusOK {
		reauth := response.StatusCode == http.StatusUnauthorized ||
			response.StatusCode == http.StatusForbidden
		if reauth {
			c.serviceToken = ""
			c.ssecurity = ""
			c.reauthRequired = true
		}
		return &AuthError{
			Code:           fmt.Sprintf("http_%d", response.StatusCode),
			Message:        "account.xiaomi.com rejected the request",
			ReauthRequired: reauth,
		}
	}

	if c.debug {
		log.Printf(
			"[xiaomi] serviceLogin status=%d content-type=%q bytes=%d json-prefix=%t",
			response.StatusCode,
			response.Header.Get("Content-Type"),
			len(body),
			bytes.HasPrefix(bytes.TrimSpace(body), []byte("&&&START&&&")),
		)
	}
	parsed, err := parseAccountResponse(body)
	if err != nil {
		return &AuthError{Message: fmt.Sprintf("unexpected account response: %v", err)}
	}
	code := string(parsed.Code)
	if code != "" && code != "0" {
		message := parsed.Description
		if message == "" {
			message = parsed.Tips
		}
		if message == "" {
			message = parsed.Message
		}
		c.serviceToken = ""
		c.ssecurity = ""
		c.reauthRequired = true
		return &AuthError{Code: code, Message: message, ReauthRequired: true}
	}
	if parsed.Ssecurity == "" {
		return &AuthError{Message: "serviceLogin returned no ssecurity"}
	}
	if region := regionFromSTSLocation(parsed.Location); region != "" {
		c.region = region
		if c.debug {
			log.Printf("[xiaomi] region detected: %s", region)
		}
	}
	if c.region == "" {
		return &AuthError{Message: "Xiaomi STS did not report a data-center region"}
	}

	userID := string(parsed.UserID)
	if userID == "" {
		userID = c.userID
	}
	serviceToken := c.cookieValue(response, "serviceToken")
	if serviceToken == "" && parsed.Location != "" {
		serviceToken, err = c.fetchServiceToken(ctx, parsed.Location, string(parsed.Nonce), parsed.Ssecurity)
		if err != nil {
			return err
		}
	}
	if serviceToken == "" {
		return &AuthError{Message: "could not obtain serviceToken from Xiaomi STS"}
	}

	c.userID = userID
	c.ssecurity = parsed.Ssecurity
	c.serviceToken = serviceToken
	c.reauthRequired = false
	if c.debug {
		log.Printf("[xiaomi] login ok")
	}
	return nil
}

func (c *Client) setCookies(base *url.URL, values map[string]string) {
	for name, value := range values {
		if value == "" {
			continue
		}
		c.httpClient.Jar.SetCookies(base, []*http.Cookie{{
			Name:  name,
			Value: value,
			Path:  "/",
		}})
	}
}

func parseAccountResponse(body []byte) (accountResponse, error) {
	text := strings.TrimSpace(string(body))
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.TrimPrefix(text, "&&&START&&&")
	var parsed accountResponse
	err := json.Unmarshal([]byte(text), &parsed)
	return parsed, err
}

func (c *Client) fetchServiceToken(ctx context.Context, location, nonce, ssecurity string) (string, error) {
	if !strings.HasPrefix(location, "http") {
		location = accountBaseURL + location
	}
	locations := []string{location}
	if signed := signSTSLocation(location, nonce, ssecurity); signed != location {
		locations = append(locations, signed)
	}

	var lastErr error
	for _, candidate := range locations {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, candidate, nil)
		if err != nil {
			lastErr = err
			continue
		}
		request.Header.Set("User-Agent", c.userAgent)
		response, err := c.httpClient.Do(request)
		if err != nil {
			lastErr = err
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		if token := c.cookieValue(response, "serviceToken"); token != "" {
			return token, nil
		}
	}
	if lastErr != nil {
		return "", &NetworkError{Operation: "security token service", Err: lastErr}
	}
	return "", &AuthError{Message: "Xiaomi STS returned no serviceToken"}
}

func (c *Client) cookieValue(response *http.Response, name string) string {
	for _, cookie := range response.Cookies() {
		if cookie.Name == name && cookie.Value != "" {
			return cookie.Value
		}
	}
	if response.Request != nil && c.httpClient.Jar != nil {
		for _, cookie := range c.httpClient.Jar.Cookies(response.Request.URL) {
			if cookie.Name == name && cookie.Value != "" {
				return cookie.Value
			}
		}
	}
	return ""
}

// regionFromSTSLocation reads the p_idc query parameter that Xiaomi puts on
// the STS login location. Example: p_idc=Europe for the de.api.io.mi.com data
// center. Unknown values return "" and leave the configured region untouched.
func regionFromSTSLocation(location string) string {
	parsed, err := url.Parse(location)
	if err != nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(parsed.Query().Get("p_idc"))) {
	case "china", "cn":
		return "cn"
	case "europe", "eu":
		return "de"
	case "india", "in":
		return "i2"
	case "russia", "ru":
		return "ru"
	case "singapore", "sg":
		return "sg"
	case "taiwan", "tw":
		return "tw"
	case "united states", "united states of america", "usa", "us", "america":
		return "us"
	default:
		return ""
	}
}

// signSTSLocation adds the clientSign parameter used by some SIDs when the
// raw STS location does not return a serviceToken.
func signSTSLocation(location, nonce, ssecurity string) string {
	if nonce == "" || strings.Contains(location, "clientSign=") {
		return location
	}
	raw := fmt.Sprintf("nonce=%s&%s", nonce, ssecurity)
	sum := sha1.Sum([]byte(raw))
	sign := base64.StdEncoding.EncodeToString(sum[:])
	separator := "?"
	if strings.Contains(location, "?") {
		separator = "&"
	}
	return location + separator + "clientSign=" + url.QueryEscape(sign)
}

func (c *Client) request(ctx context.Context, api string, payload, out any) error {
	if err := c.Authenticate(ctx); err != nil {
		return err
	}
	err := c.requestOnce(ctx, api, payload, out)
	if err == nil {
		return nil
	}

	var authErr *AuthError
	if !errors.As(err, &authErr) {
		return err
	}
	if !c.canRefresh() {
		c.markReauthRequired()
		return &AuthError{
			Code:           authErr.Code,
			Message:        authErr.Message,
			ReauthRequired: true,
		}
	}

	// The service token is short-lived. Exchange the passToken for a fresh
	// one and retry the request exactly once.
	if loginErr := c.Login(ctx); loginErr != nil {
		return loginErr
	}
	retryErr := c.requestOnce(ctx, api, payload, out)
	if retryErr == nil {
		return nil
	}
	var retryAuth *AuthError
	if errors.As(retryErr, &retryAuth) {
		c.markReauthRequired()
		return &AuthError{
			Code:           retryAuth.Code,
			Message:        retryAuth.Message,
			ReauthRequired: true,
		}
	}
	return retryErr
}

func (c *Client) apiHost() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.region == "" {
		return "", &AuthError{Message: "Xiaomi region is unknown"}
	}
	if c.region == "cn" {
		return "api.io.mi.com", nil
	}
	return c.region + ".api.io.mi.com", nil
}

type apiEnvelope struct {
	Code    flexString      `json:"code"`
	Message string          `json:"message"`
	Result  json.RawMessage `json:"result"`
}

// requestOnce signs and sends one cloud API request. It does not retry; the
// caller handles service-token refresh.
func (c *Client) requestOnce(ctx context.Context, api string, payload, out any) error {
	tokens := c.tokens()
	if tokens.serviceToken == "" || tokens.ssecurity == "" || tokens.userID == "" {
		return &AuthError{Message: "missing service token, ssecurity, or user id"}
	}

	host, err := c.apiHost()
	if err != nil {
		return err
	}
	apiURL := fmt.Sprintf("https://%s/app/%s", host, strings.TrimPrefix(api, "/"))
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	nonce, err := genNonce()
	if err != nil {
		return err
	}
	signed, err := signedNonce(tokens.ssecurity, nonce)
	if err != nil {
		return err
	}

	params := []kv{{Key: "data", Value: string(data)}}
	hash, err := sha1Sign(http.MethodPost, apiURL, params, signed)
	if err != nil {
		return err
	}
	params = append(params, kv{Key: "rc4_hash__", Value: hash})
	for i := range params {
		params[i].Value, err = encryptData(signed, params[i].Value)
		if err != nil {
			return err
		}
	}
	signature, err := sha1Sign(http.MethodPost, apiURL, params, signed)
	if err != nil {
		return err
	}
	params = append(params,
		kv{Key: "signature", Value: signature},
		kv{Key: "ssecurity", Value: tokens.ssecurity},
		kv{Key: "_nonce", Value: nonce},
	)

	form := url.Values{}
	for _, param := range params {
		form.Set(param.Key, param.Value)
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost, apiURL, strings.NewReader(form.Encode()),
	)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", c.userAgent)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-XIAOMI-PROTOCAL-FLAG-CLI", "PROTOCAL-HTTP2")
	request.Header.Set("MIOT-ENCRYPT-ALGORITHM", "ENCRYPT-RC4")
	request.Header.Set("Accept-Encoding", "identity")
	addAPICookies(request, tokens)

	response, err := c.httpClient.Do(request)
	if err != nil {
		return &NetworkError{Operation: api, Err: err}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return &NetworkError{Operation: "read " + api, Err: err}
	}
	if response.StatusCode == http.StatusUnauthorized {
		return &AuthError{Code: "http_401", Message: "unauthorized"}
	}
	if response.StatusCode != http.StatusOK {
		return &APIError{
			API:     api,
			Code:    fmt.Sprintf("http_%d", response.StatusCode),
			Message: truncate(string(body), 200),
		}
	}

	text := string(bytes.TrimSpace(body))
	if text == "" {
		return &APIError{API: api, Message: "empty response"}
	}
	if !strings.Contains(text, "message") {
		decrypted, err := decryptData(signed, text)
		if err != nil {
			return &APIError{API: api, Message: "cannot decrypt response"}
		}
		text = string(decrypted)
	}

	var envelope apiEnvelope
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		return &APIError{API: api, Message: "unexpected response"}
	}
	code := string(envelope.Code)
	if code != "" && code != "0" {
		if isAuthErrorCode(code, envelope.Message) {
			return &AuthError{Code: code, Message: envelope.Message}
		}
		return &APIError{API: api, Code: code, Message: envelope.Message}
	}
	if out != nil && len(envelope.Result) > 0 && string(envelope.Result) != "null" {
		if err := json.Unmarshal(envelope.Result, out); err != nil {
			return &APIError{API: api, Message: "cannot parse result"}
		}
	}
	if c.debug {
		log.Printf("[xiaomi] %s ok", api)
	}
	return nil
}

func addAPICookies(request *http.Request, tokens tokenSet) {
	now := time.Now()
	_, offset := now.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	timezone := fmt.Sprintf("GMT%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
	dstOffset := "0"
	if now.IsDST() {
		dstOffset = "3600000"
	}
	for _, cookie := range []*http.Cookie{
		{Name: "userId", Value: tokens.userID},
		{Name: "yetAnotherServiceToken", Value: tokens.serviceToken},
		{Name: "serviceToken", Value: tokens.serviceToken},
		{Name: "locale", Value: "en_US"},
		{Name: "timezone", Value: timezone},
		{Name: "is_daylight", Value: boolString(now.IsDST())},
		{Name: "dst_offset", Value: dstOffset},
		{Name: "channel", Value: "MI_APP_STORE"},
	} {
		request.AddCookie(cookie)
	}
}

func isAuthErrorCode(code, message string) bool {
	if code == "3" {
		return true
	}
	lower := strings.ToLower(message)
	return strings.Contains(lower, "auth err") ||
		message == "invalid signature" ||
		message == "SERVICETOKEN_EXPIRED"
}

func boolString(value bool) string {
	if value {
		return "1"
	}
	return "0"
}

func truncate(value string, length int) string {
	if len(value) <= length {
		return value
	}
	return value[:length]
}
