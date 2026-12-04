package utils

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSendHTTPRequest_SSOExpiration(t *testing.T) {
	tests := []struct {
		name          string
		setCookies    []string
		loginURL      string
		expectedError error
	}{
		{
			name:          "No cookies",
			setCookies:    nil,
			expectedError: nil,
		},
		{
			name:          "Other cookie empty",
			setCookies:    []string{"other=; Path=/"},
			expectedError: nil,
		},
		{
			name:          "uid cookie has value",
			setCookies:    []string{"uid=123; Path=/"},
			expectedError: nil,
		},
		{
			name:          "uid cookie empty",
			setCookies:    []string{"uid=; Path=/"},
			expectedError: ErrSSOExpired,
		},
		{
			name:          "prod_cftk cookie empty",
			setCookies:    []string{"prod_cftk=; Path=/"},
			expectedError: ErrSSOExpired,
		},
		{
			name:          "prod_J_SESSION_ID cookie empty",
			setCookies:    []string{"prod_J_SESSION_ID=; Path=/"},
			expectedError: ErrSSOExpired,
		},
		{
			name:          "Multiple cookies with one empty matching SSO",
			setCookies:    []string{"other=abc; Path=/", "prod_cftk=; Path=/"},
			expectedError: ErrSSOExpired,
		},
		{
			name:          "x-login-url header exists",
			setCookies:    nil,
			loginURL:      "http://sso.example.com/login",
			expectedError: ErrSSOExpired,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for _, sc := range tc.setCookies {
					w.Header().Add("Set-Cookie", sc)
				}
				if tc.loginURL != "" {
					w.Header().Set("x-login-url", tc.loginURL)
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			}))
			defer server.Close()

			_, err := SendHTTPRequest(
				context.Background(),
				"GET",
				server.URL,
				nil,
				HTTPOptions{},
				[]int{http.StatusOK},
				"TestContext",
			)

			if tc.expectedError != nil {
				if !errors.Is(err, tc.expectedError) {
					t.Errorf("expected error %v, got %v", tc.expectedError, err)
				}
			} else {
				if err != nil {
					t.Errorf("expected no error, got %v", err)
				}
			}
		})
	}
}

func TestLogHTTPErrorDetails(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer func() {
		log.SetOutput(os.Stderr)
	}()

	bodyBytes := []byte(`{"hello":"world"}`)
	req, err := http.NewRequest("POST", "http://example.com/api", bytes.NewBuffer(bodyBytes))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	LogHTTPErrorDetails("TestContext", req, http.StatusInternalServerError, []byte(`{"error":"internal"}`))

	output := logBuf.String()
	if !strings.Contains(output, "-d '{\"hello\":\"world\"}'") {
		t.Errorf("expected log output to contain request body in curl command, got: %s", output)
	}
	var statusLine string
	for _, line := range strings.Split(output, "\n") {
		if strings.Contains(line, "Remote server returned status 500") {
			statusLine = line
			break
		}
	}
	if statusLine == "" {
		t.Fatalf("expected status log line in output, got: %s", output)
	}
	if !strings.Contains(statusLine, "POST http://example.com/api") || !strings.Contains(statusLine, `{"error":"internal"}`) {
		t.Errorf("expected status log line to contain method, URL and response body, got: %s", statusLine)
	}
}

func TestSendHTTPRequest_HeaderCase(t *testing.T) {
	var rawRequestHeaders string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dump, err := httputil.DumpRequest(r, false)
		if err == nil {
			rawRequestHeaders = string(dump)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	payload := map[string]interface{}{"key": "val"}
	_, err := SendHTTPRequest(
		context.Background(),
		"POST",
		server.URL,
		payload,
		HTTPOptions{
			Headers: map[string]string{
				"Content-Type": "application/json",
			},
		},
		[]int{http.StatusOK},
		"TestHeaderCase",
	)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 验证请求报文中 Content-Type 只出现一次（没有重复 Header）
	count := strings.Count(strings.ToLower(rawRequestHeaders), "content-type:")
	if count != 1 {
		t.Errorf("expected exactly 1 'content-type:' header in raw HTTP request, but found %d times:\n%s", count, rawRequestHeaders)
	}
}

func TestNewInsecureHTTPClient_SkipTLSVerify(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"tls":"ok"}`))
	}))
	defer server.Close()

	// 1. NewInsecureHTTPClient 应跳过自签证书校验
	client := NewInsecureHTTPClient(5 * time.Second)
	body, err := SendHTTPRequestWithClient(
		context.Background(),
		client,
		http.MethodGet,
		server.URL,
		nil,
		HTTPOptions{},
		[]int{http.StatusOK},
		"TestInsecureClient",
	)
	if err != nil {
		t.Fatalf("expected NewInsecureHTTPClient to succeed against self-signed TLS server, got: %v", err)
	}
	if string(body) != `{"tls":"ok"}` {
		t.Fatalf("unexpected response body: %s", string(body))
	}

	// 2. SendHTTPRequest (client == nil) 走默认复用客户端也应跳过自签证书校验
	body2, err := SendHTTPRequest(
		context.Background(),
		http.MethodGet,
		server.URL,
		nil,
		HTTPOptions{},
		[]int{http.StatusOK},
		"TestDefaultInsecureClient",
	)
	if err != nil {
		t.Fatalf("expected SendHTTPRequest with nil client to succeed against self-signed TLS server, got: %v", err)
	}
	if string(body2) != `{"tls":"ok"}` {
		t.Fatalf("unexpected response body: %s", string(body2))
	}
}

func TestSendHTTPRequest_UnexpectedStatusIncludesURL(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"merge_request_iid is invalid"}`))
	}))
	defer server.Close()

	targetURL := server.URL + "/api/v4/projects/101/merge_requests/settings"
	_, err := SendHTTPRequest(
		context.Background(),
		http.MethodGet,
		targetURL,
		nil,
		HTTPOptions{},
		[]int{http.StatusOK},
		"GetRemoteMrSetting",
	)
	if err == nil {
		t.Fatalf("expected error for 400 response, got nil")
	}

	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected *HTTPStatusError, got %T (%v)", err, err)
	}
	if statusErr.StatusCode != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", statusErr.StatusCode)
	}
	if statusErr.Method != http.MethodGet {
		t.Errorf("expected method GET, got %q", statusErr.Method)
	}
	if !strings.Contains(statusErr.URL, "/api/v4/projects/101/merge_requests/settings") {
		t.Errorf("expected statusErr.URL to contain request path, got %q", statusErr.URL)
	}
	if !strings.Contains(err.Error(), "/api/v4/projects/101/merge_requests/settings") {
		t.Errorf("expected err.Error() to contain request URL, got %q", err.Error())
	}

	var statusLine string
	for _, line := range strings.Split(logBuf.String(), "\n") {
		if strings.Contains(line, "Remote server returned status 400") {
			statusLine = line
			break
		}
	}
	if statusLine == "" {
		t.Fatalf("expected status 400 log line, got: %s", logBuf.String())
	}
	if !strings.Contains(statusLine, targetURL) || !strings.Contains(statusLine, `{"error":"merge_request_iid is invalid"}`) {
		t.Errorf("expected status log line to contain target URL and response body, got: %s", statusLine)
	}
}

func TestSendHTTPRequest_SuppressBodyLogIncludesURLWithoutBody(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"token":"super-secret-token"}`))
	}))
	defer server.Close()

	targetURL := server.URL + "/api/v4/projects/101/mr_verify_services"
	_, err := SendHTTPRequest(
		context.Background(),
		http.MethodPost,
		targetURL,
		map[string]string{"private_key": "super-secret-private-key"},
		HTTPOptions{
			Headers: map[string]string{
				"Authorization": "Bearer super-secret-auth",
			},
			SuppressBodyLog: true,
		},
		[]int{http.StatusOK, http.StatusCreated},
		"CreateRemoteVerifyService",
	)
	if err == nil {
		t.Fatalf("expected error for 400 response, got nil")
	}

	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("expected *HTTPStatusError, got %T (%v)", err, err)
	}
	if statusErr.Method != http.MethodPost || !strings.Contains(statusErr.URL, "/api/v4/projects/101/mr_verify_services") {
		t.Errorf("unexpected statusErr method/URL: %s %s", statusErr.Method, statusErr.URL)
	}

	logOutput := logBuf.String()
	if !strings.Contains(logOutput, "POST "+targetURL) || !strings.Contains(logOutput, "status 400") || !strings.Contains(logOutput, "body log suppressed") {
		t.Errorf("expected suppressed log to contain method, URL, status 400 and suppression marker, got: %s", logOutput)
	}
	for _, secret := range []string{"super-secret-private-key", "super-secret-token", "super-secret-auth"} {
		if strings.Contains(logOutput, secret) {
			t.Fatalf("sensitive value %q leaked into suppressed log: %s", secret, logOutput)
		}
	}
}

func TestLogHTTPErrorDetails_MasksSensitiveHeaders(t *testing.T) {
	var logBuf bytes.Buffer
	log.SetOutput(&logBuf)
	defer log.SetOutput(os.Stderr)

	req, err := http.NewRequest(http.MethodPost, "http://example.com/api/v4/projects/1", bytes.NewBufferString(`{"visibility":"private"}`))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer secret-oauth-access-token-1234")
	req.Header.Set("private-token", "svc-private-token-9876")
	req.Header.Set("X-Apig-AppCode", "apig-appcode-secret-5555")
	req.Header.Set("Cookie", "session=cookie-secret-9999")
	req.Header.Set("X-Trace-Id", "trace-public-id")

	LogHTTPErrorDetails("TestMask", req, http.StatusForbidden, []byte(`{"error":"forbidden"}`))

	out := logBuf.String()
	for _, secret := range []string{
		"secret-oauth-access-token-1234",
		"svc-private-token-9876",
		"apig-appcode-secret-5555",
		"cookie-secret-9999",
	} {
		if strings.Contains(out, secret) {
			t.Fatalf("sensitive header value %q leaked into LogHTTPErrorDetails output: %s", secret, out)
		}
	}
	if !strings.Contains(out, "Bearer secr***1234") {
		t.Errorf("expected masked Bearer token in log output, got: %s", out)
	}
	if !strings.Contains(out, "trace-public-id") || !strings.Contains(out, `{"visibility":"private"}`) {
		t.Errorf("expected non-sensitive header and body preserved, got: %s", out)
	}
}
