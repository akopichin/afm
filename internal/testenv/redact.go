package testenv

// server.Config requires a redactor; this one is for a test server that holds no secrets.
func RedactSecrets(text string) string { return text }
