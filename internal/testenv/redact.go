package testenv

// RedactSecrets is the secret redactor of a test server that holds no secrets: server.Config requires one.
func RedactSecrets(text string) string { return text }
