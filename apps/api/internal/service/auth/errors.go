package auth

import (
	"net/http"
)

// Error is the auth service's transport-agnostic error. The HTTP layer maps it
// onto the API error envelope (status, code, message, details, Retry-After).
// Keeping it here (instead of importing httpapi) avoids a service→httpapi
// dependency cycle.
type Error struct {
	Status     int
	Code       string
	Message    string
	Details    any
	RetryAfter int // seconds; sets Retry-After for 429/503
	Err        error
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error { return e.Err }

func newError(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func validationErr(message string, details any) *Error {
	e := newError(http.StatusBadRequest, "validation_error", message)
	e.Details = details
	return e
}

func unauthorizedErr(message string) *Error {
	if message == "" {
		message = "请先登录"
	}
	return newError(http.StatusUnauthorized, "unauthenticated", message)
}

func notFoundErr(message string) *Error {
	if message == "" {
		message = "资源不存在或已被删除"
	}
	return newError(http.StatusNotFound, "not_found", message)
}

func invalidOTPErr(message string) *Error {
	if message == "" {
		message = "验证码不正确"
	}
	return newError(http.StatusBadRequest, "invalid_otp", message)
}

func otpExpiredErr() *Error {
	return newError(http.StatusBadRequest, "otp_expired", "验证码已过期，请重新获取")
}

func otpTooManyErr() *Error {
	return newError(http.StatusBadRequest, "otp_too_many_attempts", "验证码错误次数过多，请重新获取验证码")
}

func rateLimitedErr(message string, retryAfter int) *Error {
	if message == "" {
		message = "请求过于频繁，请稍后再试"
	}
	if retryAfter < 1 {
		retryAfter = 1
	}
	e := newError(http.StatusTooManyRequests, "rate_limited", message)
	e.RetryAfter = retryAfter
	return e
}

func mailUnavailableErr(err error) *Error {
	e := newError(http.StatusServiceUnavailable, "mail_unavailable", "邮件服务暂时不可用，请稍后重试")
	e.RetryAfter = 30
	e.Err = err
	return e
}

func internalErr(err error) *Error {
	e := newError(http.StatusInternalServerError, "internal_error", "服务内部错误，请稍后重试")
	e.Err = err
	return e
}
