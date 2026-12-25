package process

import "os"

// allowlistedEnvironment returns the small set of host variables permitted in
// externally supplied process Executors. It is shared by the pooled gRPC and
// legacy one-shot transports so the transport choice cannot change the
// executor's access to ambient daemon configuration or secrets.
func allowlistedEnvironment() []string {
	allowlist := []string{
		"PATH",
		"HOME",
		"LANG",
		"LC_ALL",
		"TZ",
		"TMPDIR",
		"SSL_CERT_FILE",
		"SSL_CERT_DIR",
	}

	env := make([]string, 0, len(allowlist)+8)
	for _, key := range allowlist {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}
