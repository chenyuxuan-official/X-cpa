package auth

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// kindTestError is the shared carrier for the helper tests below. It always
// implements ErrorKindProvider (returning the empty kind unless set), which is
// what the resolver treats as "no explicit kind".
type kindTestError struct {
	status int
	code   string
	msg    string
	kind   string
}

func (e kindTestError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "kind test error"
}

func (e kindTestError) StatusCode() int { return e.status }

func (e kindTestError) ErrorCode() string { return e.code }

func (e kindTestError) ErrorKind() cliproxyexecutor.ErrorKind {
	return cliproxyexecutor.ErrorKind(e.kind)
}

type requestScopedKindError struct{ kindTestError }

func (requestScopedKindError) IsRequestScoped() bool { return true }

type credentialScopedKindError struct{ kindTestError }

func (credentialScopedKindError) IsCredentialScoped() bool { return true }

type streamTruncatedKindError struct{ kindTestError }

func (streamTruncatedKindError) IsStreamTruncated() bool { return true }

type transientRateLimitKindError struct{ kindTestError }

func (transientRateLimitKindError) IsTransientRateLimit() bool { return true }

type tosKindError struct{ kindTestError }

func (tosKindError) IsTerminalTOSViolation() bool { return true }

type credentialRequestKindError struct{ kindTestError }

func (credentialRequestKindError) IsRequestScoped() bool    { return true }
func (credentialRequestKindError) IsCredentialScoped() bool { return true }

type credentialTransientKindError struct{ kindTestError }

func (credentialTransientKindError) IsTransientRateLimit() bool { return true }
func (credentialTransientKindError) IsCredentialScoped() bool   { return true }

type tosCredentialKindError struct{ kindTestError }

func (tosCredentialKindError) IsTerminalTOSViolation() bool { return true }
func (tosCredentialKindError) IsCredentialScoped() bool     { return true }

func TestConductorErrorKindHelpers(t *testing.T) {
	cases := []struct {
		name          string
		err           error
		wantRequest   bool
		wantTruncated bool
		wantTransient bool
		wantCred      bool
	}{
		{"nil error", nil, false, false, false, false},
		{"plain error", errors.New("boom"), false, false, false, false},
		{"request scoped interface", requestScopedKindError{}, true, false, false, false},
		{"stream truncated interface", streamTruncatedKindError{}, false, true, false, false},
		{"transient rate limit interface", transientRateLimitKindError{}, false, false, true, false},
		{"credential scope interface", credentialScopedKindError{}, false, false, false, true},
		{"credential beats request", credentialRequestKindError{}, false, false, false, true},
		{"credential beats transient", credentialTransientKindError{}, false, false, false, true},
		{"explicit request kind", kindTestError{kind: string(cliproxyexecutor.ErrorKindRequestScoped)}, true, false, false, false},
		{"explicit credential kind", kindTestError{kind: string(cliproxyexecutor.ErrorKindCredentialQuota)}, false, false, false, true},
		{"explicit transient kind", kindTestError{kind: string(cliproxyexecutor.ErrorKindTransientRateLimit)}, false, false, true, false},
		{"tos without credential scope", tosKindError{}, false, false, false, false},
		{"tos with credential scope", tosCredentialKindError{}, false, false, false, true},
		{"plain 502", kindTestError{status: http.StatusBadGateway}, false, false, false, false},
		{"transient transport 502", kindTestError{status: http.StatusBadGateway, code: "transient_transport"}, false, false, false, false},
		{"stream truncated 502", streamTruncatedKindError{kindTestError{status: http.StatusBadGateway}}, false, true, false, false},
		{"plain 429 is not credential quota", kindTestError{status: http.StatusTooManyRequests}, false, false, false, false},
		{"credential quota code on 429", kindTestError{status: http.StatusTooManyRequests, code: "credential_quota"}, false, false, false, true},
		{"request scoped code", kindTestError{code: "request_scoped"}, true, false, false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRequestScopedError(tc.err); got != tc.wantRequest {
				t.Fatalf("isRequestScopedError() = %v, want %v", got, tc.wantRequest)
			}
			if got := isStreamTruncatedError(tc.err); got != tc.wantTruncated {
				t.Fatalf("isStreamTruncatedError() = %v, want %v", got, tc.wantTruncated)
			}
			if got := isTransientRateLimitError(tc.err); got != tc.wantTransient {
				t.Fatalf("isTransientRateLimitError() = %v, want %v", got, tc.wantTransient)
			}
			if got := isCredentialScopedError(tc.err); got != tc.wantCred {
				t.Fatalf("isCredentialScopedError() = %v, want %v", got, tc.wantCred)
			}
			// A credential-scoped failure must never also report a model-scoped
			// or request-scoped classification.
			if isCredentialScopedError(tc.err) && (isTransientRateLimitError(tc.err) || isRequestScopedError(tc.err) || isStreamTruncatedError(tc.err)) {
				t.Fatalf("credential scope leaked into another classification")
			}
		})
	}
}

// TestConductorKindHelpersIgnoreStatusDefaults locks the rule that the four
// helpers stay error-level predicates: the resolver's 429/502 defaults
// (model_quota / transient_upstream) must not turn a plain status error into a
// credential, transient, truncated or request-scoped classification.
func TestConductorKindHelpersIgnoreStatusDefaults(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
		err := kindTestError{status: status}
		if isCredentialScopedError(err) || isTransientRateLimitError(err) || isStreamTruncatedError(err) || isRequestScopedError(err) {
			t.Fatalf("status %d leaked into an error-level classification", status)
		}
	}
}

// TestConductorKindHelpersFollowWrappedErrors verifies errors.As behavior is
// preserved through %w wrapping.
func TestConductorKindHelpersFollowWrappedErrors(t *testing.T) {
	wrapped := fmt.Errorf("outer: %w", credentialScopedKindError{})
	if !isCredentialScopedError(wrapped) {
		t.Fatal("wrapped credential scope was not detected")
	}
	if isRequestScopedError(wrapped) || isTransientRateLimitError(wrapped) {
		t.Fatal("wrapped credential scope leaked into another classification")
	}
}
