package executor

import (
	"net/http"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/runtime/executor/helps"
	cliproxyauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	cliproxyexecutor "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/executor"
)

// TestErrorKindGeminiZeroOutput502 verifies the real zero-output constructor
// keeps the explicit transient-transport marker: the 502 status default must
// not downgrade it to transient_upstream.
func TestErrorKindGeminiZeroOutput502(t *testing.T) {
	err := newGeminiZeroOutputStatusErr("Gemini stream closed with zero output")

	if got := err.StatusCode(); got != http.StatusBadGateway {
		t.Fatalf("StatusCode() = %d, want 502", got)
	}
	if got := err.ErrorKind(); got != cliproxyexecutor.ErrorKindTransientTransport {
		t.Fatalf("ErrorKind() = %q, want transient_transport", got)
	}
	if got := cliproxyexecutor.ResolveErrorKind(err); got != cliproxyexecutor.ErrorKindTransientTransport {
		t.Fatalf("ResolveErrorKind() = %q, want transient_transport", got)
	}
	if got := err.ErrorCode(); got != cliproxyauth.ErrorCodeTransientTransport {
		t.Fatalf("ErrorCode() = %q, want %q", got, cliproxyauth.ErrorCodeTransientTransport)
	}
}

// TestErrorKindApplyPatch502 verifies the ordinary apply_patch bad-gateway
// failure (no explicit marker) resolves to transient_upstream and is not
// mistaken for a transient transport failure.
func TestErrorKindApplyPatch502(t *testing.T) {
	err := statusErr{code: http.StatusBadGateway, msg: helps.ApplyPatchUpstreamErrorMessage}

	if got := err.ErrorKind(); got != cliproxyexecutor.ErrorKindUnknown {
		t.Fatalf("ErrorKind() = %q, want unknown (no explicit marker)", got)
	}
	if got := cliproxyexecutor.ResolveErrorKind(err); got != cliproxyexecutor.ErrorKindTransientUpstream {
		t.Fatalf("ResolveErrorKind() = %q, want transient_upstream", got)
	}
	if got := err.Error(); got != helps.ApplyPatchUpstreamErrorMessage {
		t.Fatalf("Error() = %q, want the upstream message unchanged", got)
	}
	if cliproxyexecutor.ResolveErrorKind(err) == cliproxyexecutor.ErrorKindTransientTransport {
		t.Fatal("apply_patch 502 was misclassified as transient_transport")
	}
}

// TestErrorKindStreamTruncated verifies the real Devin truncated-stream
// constructor keeps the explicit truncation classification over its 502 status.
func TestErrorKindStreamTruncated(t *testing.T) {
	err := newDevinTruncatedStreamError("upstream stream closed before terminal frame", nil)

	if got := err.ErrorKind(); got != cliproxyexecutor.ErrorKindStreamTruncated {
		t.Fatalf("ErrorKind() = %q, want stream_truncated", got)
	}
	if got := cliproxyexecutor.ResolveErrorKind(err); got != cliproxyexecutor.ErrorKindStreamTruncated {
		t.Fatalf("ResolveErrorKind() = %q, want stream_truncated", got)
	}
	if !err.IsStreamTruncated() {
		t.Fatal("IsStreamTruncated() = false, want true")
	}
}

// TestErrorKindTOSCompatibility verifies the compatibility mapping decided in
// B3: a real TOS 403 resolves to credential_quota (no TOS-only kind), while the
// terminal TOS marker stays available on the error itself.
func TestErrorKindTOSCompatibility(t *testing.T) {
	body := []byte(`{"error":{"code":403,"status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"TOS_VIOLATION","metadata":{"appeal_url":"https://example.test/appeal","appeal_url_link_text":"Appeal"}}]}}`)
	err := newAntigravityStatusErr(http.StatusForbidden, body)

	if !err.IsTerminalTOSViolation() {
		t.Fatal("IsTerminalTOSViolation() = false, want true")
	}
	if got := err.ErrorCode(); got != "tos_violation" {
		t.Fatalf("ErrorCode() = %q, want tos_violation", got)
	}
	if got := err.ErrorKind(); got != cliproxyexecutor.ErrorKindCredentialQuota {
		t.Fatalf("ErrorKind() = %q, want credential_quota", got)
	}
	if got := cliproxyexecutor.ResolveErrorKind(err); got != cliproxyexecutor.ErrorKindCredentialQuota {
		t.Fatalf("ResolveErrorKind() = %q, want credential_quota", got)
	}
	meta := err.TOSAppealMetadata()
	if meta["tos_appeal_url"] != "https://example.test/appeal" {
		t.Fatalf("TOS appeal metadata lost: %v", meta)
	}
}

type credential429Cause struct{}

func (credential429Cause) Error() string            { return "upstream 429 during project discovery" }
func (credential429Cause) StatusCode() int          { return http.StatusTooManyRequests }
func (credential429Cause) IsCredentialScoped() bool { return true }

// TestErrorKindCredential429 verifies the real project-id discovery wrapper
// keeps a credential-scoped 429 out of the model_quota default.
func TestErrorKindCredential429(t *testing.T) {
	err := missingAntigravityProjectIDError(credential429Cause{})

	if got := err.StatusCode(); got != http.StatusTooManyRequests {
		t.Fatalf("StatusCode() = %d, want 429", got)
	}
	if !err.IsCredentialScoped() {
		t.Fatal("IsCredentialScoped() = false, want true")
	}
	if got := err.ErrorKind(); got != cliproxyexecutor.ErrorKindCredentialQuota {
		t.Fatalf("ErrorKind() = %q, want credential_quota", got)
	}
	if got := cliproxyexecutor.ResolveErrorKind(err); got != cliproxyexecutor.ErrorKindCredentialQuota {
		t.Fatalf("ResolveErrorKind() = %q, want credential_quota", got)
	}
	if cliproxyexecutor.ResolveErrorKind(err) == cliproxyexecutor.ErrorKindModelQuota {
		t.Fatal("credential 429 was downgraded to model_quota")
	}
}
