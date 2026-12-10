package svcerr

import (
	"errors"
	"net/http"
)

// ErrOAuthUnavailable 表示用户未授权、凭证已失效或刷新失败，调用方应回落服务 token。
var ErrOAuthUnavailable = errors.New("codehub oauth credential unavailable")

// ServiceError 表示业务领域错误，携带建议 HTTP 状态码、错误消息与附加字段
type ServiceError struct {
	StatusCode int
	Message    string
	Err        error
	Details    map[string]interface{}
}

func (e *ServiceError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return http.StatusText(e.StatusCode)
}

func (e *ServiceError) Unwrap() error {
	return e.Err
}

// NewServiceError 构造指定 HTTP 状态码与消息的业务错误
func NewServiceError(statusCode int, message string) *ServiceError {
	return &ServiceError{
		StatusCode: statusCode,
		Message:    message,
	}
}

// WrapServiceError 包装底层错误并保留原始错误链（确保 errors.Is 可命中 utils.ErrSSOExpired 等哨兵）
func WrapServiceError(statusCode int, message string, err error) *ServiceError {
	return &ServiceError{
		StatusCode: statusCode,
		Message:    message,
		Err:        err,
	}
}

// WithDetails 附加额外的响应 JSON 字段（如 sync_results、sync_status 等）
func (e *ServiceError) WithDetails(details map[string]interface{}) *ServiceError {
	e.Details = details
	return e
}

// AsServiceError 从错误链提取 ServiceError
func AsServiceError(err error) (*ServiceError, bool) {
	var se *ServiceError
	if errors.As(err, &se) {
		return se, true
	}
	return nil, false
}
