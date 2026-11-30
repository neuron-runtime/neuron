package capabilityruntime

import (
	"regexp"
)

// Errors and progress messages from lower layers may embed registry URLs with
// userinfo or query credentials. The CLI is the last boundary before output, so
// it removes those secrets while preserving the host and path that make a
// diagnostic actionable. The replacements are idempotent.
var (
	urlUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
	querySecret = regexp.MustCompile(`(?i)([?&](?:token|access_token|password|passwd|secret|api[_-]?key|apikey|auth|authorization)=)[^&\s]+`)
	namedSecret = regexp.MustCompile(`(?i)\b(token|password|passwd|secret|api[_-]?key|apikey|authorization)\s*[=:]\s*(?:Bearer\s+)?[^\s&,;"')]+`)
	bearerToken = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`)
)

// scrubDiagnostics removes credentials from a diagnostic string. It does not
// alter local filesystem paths or ordinary error context.
func scrubDiagnostics(text string) string {
	text = urlUserinfo.ReplaceAllString(text, "${1}***@")
	text = querySecret.ReplaceAllString(text, "${1}***")
	text = namedSecret.ReplaceAllString(text, "${1}=***")
	return bearerToken.ReplaceAllString(text, "Bearer ***")
}

// scrubbedError preserves the cause for errors.Is while replacing the message
// the root command prints on stderr with a credential-free version.
type scrubbedError struct {
	message string
	cause   error
}

func (e *scrubbedError) Error() string { return e.message }

func (e *scrubbedError) Unwrap() error { return e.cause }

func scrubError(err error) error {
	if err == nil {
		return nil
	}
	clean := scrubDiagnostics(err.Error())
	if clean == err.Error() {
		return err
	}
	return &scrubbedError{message: clean, cause: err}
}
