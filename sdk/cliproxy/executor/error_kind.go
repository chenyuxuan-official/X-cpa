package executor

import (
	"errors"
	"net/http"
	"strings"
)

// ErrorKind is the normalized classification of an execution failure. It is an
// optional, additive signal: errors keep their existing interfaces and message
// text, and consumers fall back to the historical status-based logic whenever
// no kind is available.
//
// The nine values shared with sdk/pluginabi must stay byte-identical to the
// plugin ErrorCode constants so a plugin failure and a host failure classify
// the same way.
type ErrorKind string

const (
	// ErrorKindUnknown means no reliable classification was found.
	ErrorKindUnknown ErrorKind = ""

	// ErrorKindRequestScoped marks a failure caused by the request itself.
	ErrorKindRequestScoped ErrorKind = "request_scoped"
	// ErrorKindCredentialQuota marks a refusal that limits the whole credential.
	ErrorKindCredentialQuota ErrorKind = "credential_quota"
	// ErrorKindTransientRateLimit marks a transient per-model capacity limit.
	ErrorKindTransientRateLimit ErrorKind = "transient_rate_limit"
	// ErrorKindTransientTransport marks a pre-HTTP transport failure.
	ErrorKindTransientTransport ErrorKind = "transient_transport"
	// ErrorKindStreamTruncated marks an accepted stream without a terminal frame.
	ErrorKindStreamTruncated ErrorKind = "stream_truncated"
	// ErrorKindConnectionLifecycle marks a client disconnect or session close.
	ErrorKindConnectionLifecycle ErrorKind = "connection_lifecycle"
	// ErrorKindForceCooldown marks a failure that must enforce cooldown.
	ErrorKindForceCooldown ErrorKind = "force_cooldown"
	// ErrorKindModelNotFound marks a model unavailable on the credential.
	ErrorKindModelNotFound ErrorKind = "model_not_found"
	// ErrorKindNotImplemented marks an unsupported optional capability.
	ErrorKindNotImplemented ErrorKind = "not_implemented"

	// ErrorKindModelQuota is the default for a plain 429: the reporting model's
	// quota is exhausted, which keeps the historical model-level quota backoff.
	ErrorKindModelQuota ErrorKind = "model_quota"
	// ErrorKindTransientUpstream is the default for a plain 502: the upstream
	// failed transiently, which keeps the historical transient cooldown.
	ErrorKindTransientUpstream ErrorKind = "transient_upstream"
)

// String returns the wire value of the kind.
func (k ErrorKind) String() string { return string(k) }

// IsKnownErrorKind reports whether k is one of the defined kinds. The empty
// value and arbitrary strings are rejected so a bad explicit kind cannot
// suppress the remaining classification tiers.
func IsKnownErrorKind(k ErrorKind) bool {
	switch k {
	case ErrorKindRequestScoped,
		ErrorKindCredentialQuota,
		ErrorKindTransientRateLimit,
		ErrorKindTransientTransport,
		ErrorKindStreamTruncated,
		ErrorKindConnectionLifecycle,
		ErrorKindForceCooldown,
		ErrorKindModelNotFound,
		ErrorKindNotImplemented,
		ErrorKindModelQuota,
		ErrorKindTransientUpstream:
		return true
	default:
		return false
	}
}

// ErrorKindProvider lets an error declare its kind explicitly. It is an
// optional interface: implementers keep every existing method untouched.
type ErrorKindProvider interface {
	ErrorKind() ErrorKind
}

// ResolveErrorKind classifies err with the agreed precedence:
//
//	explicit known kind > semantic interfaces > ErrorCode > status code > unknown
//
// The semantic interfaces are checked in the order the conductor relies on, so
// a credential-scoped failure never degrades to a model-scoped one. The text of
// err is never inspected.
func ResolveErrorKind(err error) ErrorKind {
	if err == nil {
		return ErrorKindUnknown
	}

	// 1. Explicit kind wins when it is one of the known values.
	var provider ErrorKindProvider
	if errors.As(err, &provider) && provider != nil {
		if kind := provider.ErrorKind(); IsKnownErrorKind(kind) {
			return kind
		}
	}

	// 2. Semantic interfaces, ordered like the cooldown pipeline. Terminal TOS
	// failures have no dedicated kind yet, so they resolve to credential scope;
	// the conductor still handles the terminal suspension before cooldown.
	if isTOSViolation(err) {
		return ErrorKindCredentialQuota
	}
	if isCredentialScoped(err) {
		return ErrorKindCredentialQuota
	}
	if isStreamTruncated(err) {
		return ErrorKindStreamTruncated
	}
	if isTransientRateLimit(err) {
		return ErrorKindTransientRateLimit
	}
	if isRequestScoped(err) {
		return ErrorKindRequestScoped
	}

	// 3. Machine-readable error code.
	if kind := errorKindFromCode(errorCodeOf(err)); kind != ErrorKindUnknown {
		return kind
	}

	// 4. Status-code defaults, limited to the two statuses whose meaning is
	// already unambiguous in the pipeline.
	switch statusCodeOf(err) {
	case http.StatusTooManyRequests:
		return ErrorKindModelQuota
	case http.StatusBadGateway:
		return ErrorKindTransientUpstream
	}

	return ErrorKindUnknown
}

// errorCodeOf returns the trimmed machine-readable code carried by err.
func errorCodeOf(err error) string {
	var coder interface{ ErrorCode() string }
	if !errors.As(err, &coder) || coder == nil {
		return ""
	}
	return strings.TrimSpace(coder.ErrorCode())
}

// statusCodeOf returns the HTTP-like status carried by err, or zero.
func statusCodeOf(err error) int {
	var coder interface{ StatusCode() int }
	if !errors.As(err, &coder) || coder == nil {
		return 0
	}
	return coder.StatusCode()
}

// isTOSViolation reports a terminal terms-of-service suspension.
func isTOSViolation(err error) bool {
	var marker interface{ IsTerminalTOSViolation() bool }
	return errors.As(err, &marker) && marker != nil && marker.IsTerminalTOSViolation()
}

// isCredentialScoped reports a failure that limits the whole credential.
func isCredentialScoped(err error) bool {
	var marker interface{ IsCredentialScoped() bool }
	return errors.As(err, &marker) && marker != nil && marker.IsCredentialScoped()
}

// isStreamTruncated reports an accepted stream that ended without a terminal frame.
func isStreamTruncated(err error) bool {
	var truncated StreamTruncatedError
	return errors.As(err, &truncated) && truncated != nil && truncated.IsStreamTruncated()
}

// isTransientRateLimit reports a transient per-model capacity limit. A
// credential-scoped failure is never downgraded to this kind.
func isTransientRateLimit(err error) bool {
	if isCredentialScoped(err) {
		return false
	}
	var transient TransientRateLimitError
	return errors.As(err, &transient) && transient != nil && transient.IsTransientRateLimit()
}

// isRequestScoped reports a failure caused by the request. A credential-scoped
// failure is never downgraded to this kind.
func isRequestScoped(err error) bool {
	if isCredentialScoped(err) {
		return false
	}
	var scoped RequestScopedError
	return errors.As(err, &scoped) && scoped != nil && scoped.IsRequestScoped()
}

// errorKindFromCode maps the nine plugin-compatible error codes to a kind.
func errorKindFromCode(code string) ErrorKind {
	switch code {
	case string(ErrorKindRequestScoped):
		return ErrorKindRequestScoped
	case string(ErrorKindCredentialQuota):
		return ErrorKindCredentialQuota
	case string(ErrorKindTransientRateLimit):
		return ErrorKindTransientRateLimit
	case string(ErrorKindTransientTransport):
		return ErrorKindTransientTransport
	case string(ErrorKindStreamTruncated):
		return ErrorKindStreamTruncated
	case string(ErrorKindConnectionLifecycle):
		return ErrorKindConnectionLifecycle
	case string(ErrorKindForceCooldown):
		return ErrorKindForceCooldown
	case string(ErrorKindModelNotFound):
		return ErrorKindModelNotFound
	case string(ErrorKindNotImplemented):
		return ErrorKindNotImplemented
	default:
		return ErrorKindUnknown
	}
}
