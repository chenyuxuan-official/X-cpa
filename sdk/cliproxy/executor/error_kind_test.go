package executor

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginabi"
)

// baseError carries an optional status code, error code and message.
type baseError struct {
	status int
	code   string
	msg    string
}

func (e baseError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "base error"
}

func (e baseError) StatusCode() int { return e.status }

func (e baseError) ErrorCode() string { return e.code }

// requestScopedError implements only the request-scoped interface.
type requestScopedError struct{ baseError }

func (e requestScopedError) IsRequestScoped() bool { return true }

// credentialScopedError implements only the credential-scoped interface.
type credentialScopedError struct{ baseError }

func (e credentialScopedError) IsCredentialScoped() bool { return true }

// streamTruncatedError implements only the stream-truncated interface.
type streamTruncatedError struct{ baseError }

func (e streamTruncatedError) IsStreamTruncated() bool { return true }

// transientRateLimitError implements only the transient rate-limit interface.
type transientRateLimitError struct{ baseError }

func (e transientRateLimitError) IsTransientRateLimit() bool { return true }

// tosViolationError implements only the terminal TOS interface.
type tosViolationError struct{ baseError }

func (e tosViolationError) IsTerminalTOSViolation() bool { return true }

// transientCredentialError implements both transient rate-limit and credential scope.
type transientCredentialError struct{ baseError }

func (e transientCredentialError) IsTransientRateLimit() bool { return true }
func (e transientCredentialError) IsCredentialScoped() bool   { return true }

// requestCredentialError implements both request scope and credential scope.
type requestCredentialError struct{ baseError }

func (e requestCredentialError) IsRequestScoped() bool    { return true }
func (e requestCredentialError) IsCredentialScoped() bool { return true }

// tosCredentialError implements both terminal TOS and credential scope.
type tosCredentialError struct{ baseError }

func (e tosCredentialError) IsTerminalTOSViolation() bool { return true }
func (e tosCredentialError) IsCredentialScoped() bool     { return true }

// explicitKindError declares a kind on top of the base signals.
type explicitKindError struct {
	baseError
	kind ErrorKind
}

func (e explicitKindError) ErrorKind() ErrorKind { return e.kind }

// nilSafeKindError is used to exercise typed-nil providers.
type nilSafeKindError struct{ kind ErrorKind }

func (e *nilSafeKindError) Error() string {
	if e == nil {
		return "nil kind error"
	}
	return "kind error"
}

func (e *nilSafeKindError) ErrorKind() ErrorKind {
	if e == nil {
		return ErrorKindUnknown
	}
	return e.kind
}

func TestErrorKindMatchesPluginABI(t *testing.T) {
	pairs := map[ErrorKind]string{
		ErrorKindRequestScoped:       pluginabi.ErrorCodeRequestScoped,
		ErrorKindCredentialQuota:     pluginabi.ErrorCodeCredentialQuota,
		ErrorKindTransientRateLimit:  pluginabi.ErrorCodeTransientRateLimit,
		ErrorKindTransientTransport:  pluginabi.ErrorCodeTransientTransport,
		ErrorKindStreamTruncated:     pluginabi.ErrorCodeStreamTruncated,
		ErrorKindConnectionLifecycle: pluginabi.ErrorCodeConnectionLifecycle,
		ErrorKindForceCooldown:       pluginabi.ErrorCodeForceCooldown,
		ErrorKindModelNotFound:       pluginabi.ErrorCodeModelNotFound,
		ErrorKindNotImplemented:      pluginabi.ErrorCodeNotImplemented,
	}
	if len(pairs) != 9 {
		t.Fatalf("expected 9 plugin-compatible kinds, got %d", len(pairs))
	}
	for kind, code := range pairs {
		if string(kind) != code {
			t.Fatalf("kind %q != plugin code %q", string(kind), code)
		}
	}
}

func TestIsKnownErrorKind(t *testing.T) {
	known := []ErrorKind{
		ErrorKindRequestScoped,
		ErrorKindCredentialQuota,
		ErrorKindTransientRateLimit,
		ErrorKindTransientTransport,
		ErrorKindStreamTruncated,
		ErrorKindConnectionLifecycle,
		ErrorKindForceCooldown,
		ErrorKindModelNotFound,
		ErrorKindNotImplemented,
		ErrorKindModelQuota,
		ErrorKindTransientUpstream,
	}
	if len(known) != 11 {
		t.Fatalf("expected 11 known kinds, got %d", len(known))
	}
	for _, kind := range known {
		if !IsKnownErrorKind(kind) {
			t.Fatalf("IsKnownErrorKind(%q) = false, want true", kind)
		}
	}

	for _, kind := range []ErrorKind{ErrorKindUnknown, ErrorKind("bogus"), ErrorKind("REQUEST_SCOPED"), ErrorKind(" model_quota")} {
		if IsKnownErrorKind(kind) {
			t.Fatalf("IsKnownErrorKind(%q) = true, want false", kind)
		}
	}
}

func TestResolveErrorKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ErrorKind
	}{
		{"nil error", nil, ErrorKindUnknown},
		{"plain error", errors.New("boom"), ErrorKindUnknown},

		{"explicit model quota beats 502", explicitKindError{baseError{status: http.StatusBadGateway}, ErrorKindModelQuota}, ErrorKindModelQuota},
		{"explicit transient upstream beats 429", explicitKindError{baseError{status: http.StatusTooManyRequests}, ErrorKindTransientUpstream}, ErrorKindTransientUpstream},
		{"explicit unknown kind degrades to status", explicitKindError{baseError{status: http.StatusTooManyRequests}, ErrorKind("bogus")}, ErrorKindModelQuota},
		{"explicit empty kind degrades to status", explicitKindError{baseError{status: http.StatusBadGateway}, ErrorKindUnknown}, ErrorKindTransientUpstream},
		{"explicit unknown kind without other signals", explicitKindError{baseError{}, ErrorKind("bogus")}, ErrorKindUnknown},

		{"request scoped interface", requestScopedError{}, ErrorKindRequestScoped},
		{"credential scoped interface", credentialScopedError{}, ErrorKindCredentialQuota},
		{"stream truncated interface", streamTruncatedError{}, ErrorKindStreamTruncated},
		{"transient rate limit interface", transientRateLimitError{}, ErrorKindTransientRateLimit},
		{"transient plus credential stays credential", transientCredentialError{}, ErrorKindCredentialQuota},
		{"request plus credential stays credential", requestCredentialError{}, ErrorKindCredentialQuota},
		{"tos interface", tosViolationError{}, ErrorKindCredentialQuota},
		{"tos plus credential stays credential", tosCredentialError{}, ErrorKindCredentialQuota},
		{"credential interface beats 502", credentialScopedError{baseError{status: http.StatusBadGateway}}, ErrorKindCredentialQuota},

		{"error code request scoped", baseError{code: string(ErrorKindRequestScoped)}, ErrorKindRequestScoped},
		{"error code credential quota with 429", baseError{status: http.StatusTooManyRequests, code: string(ErrorKindCredentialQuota)}, ErrorKindCredentialQuota},
		{"error code model not found", baseError{code: string(ErrorKindModelNotFound)}, ErrorKindModelNotFound},
		{"error code not implemented", baseError{code: string(ErrorKindNotImplemented)}, ErrorKindNotImplemented},
		{"unknown code falls back to 502", baseError{status: http.StatusBadGateway, code: "weird"}, ErrorKindTransientUpstream},
		{"unknown code falls back to 429", baseError{status: http.StatusTooManyRequests, code: "weird"}, ErrorKindModelQuota},
		{"code beats status", baseError{status: http.StatusTooManyRequests, code: string(ErrorKindTransientRateLimit)}, ErrorKindTransientRateLimit},

		{"plain 429", baseError{status: http.StatusTooManyRequests}, ErrorKindModelQuota},
		{"plain 502", baseError{status: http.StatusBadGateway}, ErrorKindTransientUpstream},
		{"plain 401", baseError{status: http.StatusUnauthorized}, ErrorKindUnknown},
		{"plain 403", baseError{status: http.StatusForbidden}, ErrorKindUnknown},
		{"plain 404", baseError{status: http.StatusNotFound}, ErrorKindUnknown},
		{"plain 499", baseError{status: 499}, ErrorKindUnknown},
		{"plain 500", baseError{status: http.StatusInternalServerError}, ErrorKindUnknown},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveErrorKind(tc.err); got != tc.want {
				t.Fatalf("ResolveErrorKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveErrorKindUnwraps(t *testing.T) {
	inner := credentialScopedError{baseError{status: http.StatusTooManyRequests}}
	wrapped := fmt.Errorf("execute failed: %w", inner)
	if got := ResolveErrorKind(wrapped); got != ErrorKindCredentialQuota {
		t.Fatalf("wrapped credential scope = %q, want %q", got, ErrorKindCredentialQuota)
	}
	if !errors.Is(wrapped, inner) {
		t.Fatal("errors.Is lost the wrapped cause")
	}

	scoped := requestScopedError{}
	if got := ResolveErrorKind(fmt.Errorf("outer: %w", scoped)); got != ErrorKindRequestScoped {
		t.Fatalf("wrapped request scope = %q, want %q", got, ErrorKindRequestScoped)
	}
}

func TestResolveErrorKindPluginABIErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want ErrorKind
	}{
		{"credential quota", &pluginabi.Error{Code: pluginabi.ErrorCodeCredentialQuota, HTTPStatus: http.StatusTooManyRequests}, ErrorKindCredentialQuota},
		{"stream truncated", &pluginabi.Error{Code: pluginabi.ErrorCodeStreamTruncated}, ErrorKindStreamTruncated},
		{"model not found", &pluginabi.Error{Code: pluginabi.ErrorCodeModelNotFound, HTTPStatus: http.StatusNotFound}, ErrorKindModelNotFound},
		{"not implemented", &pluginabi.Error{Code: pluginabi.ErrorCodeNotImplemented, HTTPStatus: http.StatusNotImplemented}, ErrorKindNotImplemented},
		{"request scoped code", &pluginabi.Error{Code: pluginabi.ErrorCodeRequestScoped}, ErrorKindRequestScoped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveErrorKind(tc.err); got != tc.want {
				t.Fatalf("ResolveErrorKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestResolveErrorKindKeepsMessage(t *testing.T) {
	errs := []error{
		baseError{status: http.StatusTooManyRequests, msg: "rate limited"},
		credentialScopedError{baseError{msg: "quota"}},
		transientRateLimitError{baseError{msg: "capacity"}},
		errors.New("plain"),
	}
	for _, err := range errs {
		before := err.Error()
		_ = ResolveErrorKind(err)
		if after := err.Error(); after != before {
			t.Fatalf("ResolveErrorKind changed the message: %q -> %q", before, after)
		}
	}
}

func TestResolveErrorKindTypedNil(t *testing.T) {
	var typedNil *nilSafeKindError
	var err error = typedNil
	if got := ResolveErrorKind(err); got != ErrorKindUnknown {
		t.Fatalf("typed nil provider = %q, want %q", got, ErrorKindUnknown)
	}

	withKind := &nilSafeKindError{kind: ErrorKindTransientUpstream}
	if got := ResolveErrorKind(withKind); got != ErrorKindTransientUpstream {
		t.Fatalf("explicit kind from provider = %q, want %q", got, ErrorKindTransientUpstream)
	}
}
