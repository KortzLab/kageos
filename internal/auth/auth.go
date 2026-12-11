// Package auth manages panel accounts: first-run setup, password and TOTP
// sign-in with recovery codes, account lockout, and server-side sessions.
package auth

// ValidationError reports input that cannot be accepted. Message is written
// for the person filling in the form.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return e.Field + ": " + e.Message
}
