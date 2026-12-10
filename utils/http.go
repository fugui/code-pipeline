package utils

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// ErrSSOExpired 定义 SSO 过期错误
var ErrSSOExpired = errors.New("SSO session expired")

// HTTPOptions 定义 HTTP 请求的附加参数
type HTTPOptions struct {
	Headers         map[string]string
	QueryParams     map[string]string
	SuppressBodyLog bool
}

// HTTPStatusError 表示远端返回了非预期 HTTP 状态码的错误，保留请求方法、URL、状态码与响应体供上层解析与排查
type HTTPStatusError struct {
	Method     string
	URL        string
	StatusCode int
	Body       []byte
}

func (e *HTTPStatusError) Error() string {
	if e.Method != "" && e.URL != "" {
		return fmt.Sprintf("remote API %s %s returned status code %d", e.Method, e.URL, e.StatusCode)
	}
	if e.URL != "" {
		return fmt.Sprintf("remote API %s returned status code %d", e.URL, e.StatusCode)
	}
	return fmt.Sprintf("remote API returned status code %d", e.StatusCode)
}

// maskSensitiveHeaderValue 对敏感请求头的值做脱敏处理，保留认证方案前缀（如 Bearer / Basic）。
func maskSensitiveHeaderValue(name, value string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "private-token", "x-apig-appcode", "x-auth-token", "x-api-key", "cookie", "set-cookie", "cftk":
		trimmed := strings.TrimSpace(value)
		if parts := strings.SplitN(trimmed, " ", 2); len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			scheme := strings.ToLower(strings.TrimSpace(parts[0]))
			if scheme == "bearer" || scheme == "basic" || scheme == "token" {
				return parts[0] + " " + MaskToken(parts[1])
			}
		}
		return MaskToken(trimmed)
	default:
		return value
	}
}

// LogHTTPErrorDetails 打印详细的 HTTP 错误日志，包括等价的 curl 调试命令及三方返回的原始报文（敏感请求头自动脱敏）
func LogHTTPErrorDetails(contextMsg string, req *http.Request, statusCode int, respBody []byte) {
	var curlHeaders []string
	for name, values := range req.Header {
		for _, value := range values {
			masked := maskSensitiveHeaderValue(name, value)
			escapedValue := strings.ReplaceAll(masked, "'", "'\\''")
			curlHeaders = append(curlHeaders, fmt.Sprintf("-H '%s: %s'", name, escapedValue))
		}
	}

	var bodyStr string
	if req.GetBody != nil {
		bodyReadCloser, err := req.GetBody()
		if err == nil {
			bodyBytes, err := io.ReadAll(bodyReadCloser)
			if err == nil {
				bodyStr = string(bodyBytes)
			}
			bodyReadCloser.Close()
		}
	}

	curlCmd := fmt.Sprintf("curl -X %s '%s' %s", req.Method, req.URL.String(), strings.Join(curlHeaders, " "))
	if bodyStr != "" {
		escapedBody := strings.ReplaceAll(bodyStr, "'", "'\\''")
		curlCmd = fmt.Sprintf("%s -d '%s'", curlCmd, escapedBody)
	}

	log.Printf("[%s] Curl Command:\n%s\n", contextMsg, curlCmd)
	log.Printf("[%s] Remote server returned status %d for %s %s. Response Body: %s\n", contextMsg, statusCode, req.Method, req.URL.String(), string(respBody))
}

// NewInsecureHTTPClient 构造复用默认传输参数且跳过服务端 TLS 证书校验的 HTTP 客户端。
func NewInsecureHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	if tr.TLSClientConfig == nil {
		tr.TLSClientConfig = &tls.Config{}
	}
	tr.TLSClientConfig.InsecureSkipVerify = true
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

var defaultInsecureHTTPClient = NewInsecureHTTPClient(30 * time.Second)

// SendHTTPRequest 封装统一的 HTTP 请求发送与错误处理逻辑，Payload 支持 map[string]interface{}、[]interface{} 等可 JSON 序列化的 Go 对象或 nil
func SendHTTPRequest(ctx context.Context, method, rawURL string, payload interface{}, opt HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	return SendHTTPRequestWithClient(ctx, nil, method, rawURL, payload, opt, expectedStatuses, contextMsg)
}

// SendHTTPRequestWithClient 支持注入自定义 *http.Client 的统一 HTTP 请求发送函数
func SendHTTPRequestWithClient(ctx context.Context, client *http.Client, method, rawURL string, payload interface{}, opt HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, error) {
	body, _, err := SendHTTPRequestWithMeta(ctx, client, method, rawURL, payload, opt, expectedStatuses, contextMsg)
	return body, err
}

// SendHTTPRequestWithMeta 发送 HTTP 请求并返回响应体与响应头
func SendHTTPRequestWithMeta(ctx context.Context, client *http.Client, method, rawURL string, payload interface{}, opt HTTPOptions, expectedStatuses []int, contextMsg string) ([]byte, http.Header, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse URL %s: %v", rawURL, err)
	}

	if len(opt.QueryParams) > 0 {
		q := u.Query()
		for k, v := range opt.QueryParams {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
	}

	var bodyReader io.Reader
	if payload != nil {
		jsonBytes, err := json.Marshal(payload)
		if err != nil {
			log.Printf("[%s] Failed to marshal request payload: %v | Raw Payload: %#v\n", contextMsg, err, payload)
			return nil, nil, fmt.Errorf("failed to marshal request payload: %w", err)
		}
		bodyReader = bytes.NewReader(jsonBytes)
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create HTTP request: %v", err)
	}

	req.Header = make(http.Header)
	if payload != nil {
		req.Header["content-type"] = []string{"application/json"}
	}

	for k, v := range opt.Headers {
		if strings.EqualFold(k, "host") {
			req.Host = v
			req.Header["Host"] = []string{v}
		} else {
			req.Header[strings.ToLower(k)] = []string{v}
		}
	}

	// ⚠️ 重要说明：上方逻辑为了严格兼容三方系统，强制对所有自定义 Header Key 进行了 strings.ToLower(k) 直接存入 map，
	// 这会绕过标准库 CanonicalHeaderKey 机制，使得请求头中的键实际存储为全小写的 "accept"。
	// 因此此处必须显式检查 req.Header["accept"]，若未传递则设置默认值，严禁随意删除或重构！
	if len(req.Header["accept"]) == 0 {
		req.Header["accept"] = []string{"application/json, text/plain, */*"}
	}

	if client == nil {
		client = defaultInsecureHTTPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to execute remote request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read response body for %s %s: %v", req.Method, req.URL.String(), err)
	}

	// 检查响应 Header 中是否存在 x-login-url，或 set-cookie: uid/prod_cftk/prod_J_SESSION_ID 为空; 代表 SSO 过期
	if resp.Header.Get("x-login-url") != "" {
		if !opt.SuppressBodyLog {
			LogHTTPErrorDetails(contextMsg+" [SSO Expired: x-login-url detected]", req, resp.StatusCode, body)
		} else {
			log.Printf("[%s] [SSO Expired: x-login-url detected] Remote server returned status %d for %s %s (body log suppressed)\n", contextMsg, resp.StatusCode, req.Method, req.URL.String())
		}
		return nil, nil, ErrSSOExpired
	}

	for _, cookie := range resp.Cookies() {
		if slices.Contains([]string{"uid", "prod_cftk", "prod_J_SESSION_ID"}, cookie.Name) && cookie.Value == "" {
			if !opt.SuppressBodyLog {
				LogHTTPErrorDetails(contextMsg+" [SSO Expired: empty auth cookie detected]", req, resp.StatusCode, body)
			} else {
				log.Printf("[%s] [SSO Expired: empty auth cookie detected] Remote server returned status %d for %s %s (body log suppressed)\n", contextMsg, resp.StatusCode, req.Method, req.URL.String())
			}
			return nil, nil, ErrSSOExpired
		}
	}

	isExpected := false
	for _, status := range expectedStatuses {
		if resp.StatusCode == status {
			isExpected = true
			break
		}
	}

	if !isExpected {
		if !opt.SuppressBodyLog {
			LogHTTPErrorDetails(contextMsg, req, resp.StatusCode, body)
		} else {
			log.Printf("[%s] Remote server returned status %d for %s %s (body log suppressed)\n", contextMsg, resp.StatusCode, req.Method, req.URL.String())
		}
		return nil, resp.Header.Clone(), &HTTPStatusError{
			Method:     req.Method,
			URL:        req.URL.String(),
			StatusCode: resp.StatusCode,
			Body:       body,
		}
	}

	// 临时把非 GET 请求打印出来， 调试一下代码
	if strings.ToUpper(req.Method) != "GET" && !opt.SuppressBodyLog {
		LogHTTPErrorDetails(contextMsg, req, resp.StatusCode, body)
	}
	return body, resp.Header.Clone(), nil
}

// IsHTTPStatus 判断错误链中是否包含指定 HTTP 状态码的 HTTPStatusError。
func IsHTTPStatus(err error, statusCode int) bool {
	var statusErr *HTTPStatusError
	return errors.As(err, &statusErr) && statusErr.StatusCode == statusCode
}
