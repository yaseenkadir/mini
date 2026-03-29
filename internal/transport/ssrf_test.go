package transport

import (
	"testing"
)

func TestValidateURL(t *testing.T) {
	t.Run("accepts public https", func(t *testing.T) {
		if err := ValidateURL("https://mcp.example.com/api"); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("accepts public http", func(t *testing.T) {
		if err := ValidateURL("http://mcp.example.com/api"); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("rejects non-http scheme", func(t *testing.T) {
		if err := ValidateURL("ftp://mcp.example.com"); err == nil {
			t.Error("expected error for ftp scheme")
		}
	})

	t.Run("rejects localhost", func(t *testing.T) {
		if err := ValidateURL("http://localhost:8080"); err == nil {
			t.Error("expected error for localhost")
		}
	})

	t.Run("rejects subdomain of localhost", func(t *testing.T) {
		if err := ValidateURL("http://evil.localhost:8080"); err == nil {
			t.Error("expected error for evil.localhost")
		}
	})

	t.Run("rejects .local hostname", func(t *testing.T) {
		if err := ValidateURL("http://internal.local"); err == nil {
			t.Error("expected error for .local hostname")
		}
	})

	t.Run("rejects .internal hostname", func(t *testing.T) {
		if err := ValidateURL("http://db.internal"); err == nil {
			t.Error("expected error for .internal hostname")
		}
	})

	t.Run("rejects loopback IP", func(t *testing.T) {
		if err := ValidateURL("http://127.0.0.1:8080"); err == nil {
			t.Error("expected error for 127.0.0.1")
		}
	})

	t.Run("rejects 127.x.x.x range", func(t *testing.T) {
		if err := ValidateURL("http://127.1.2.3"); err == nil {
			t.Error("expected error for 127.1.2.3")
		}
	})

	t.Run("rejects private 10.x.x.x", func(t *testing.T) {
		if err := ValidateURL("http://10.0.0.1"); err == nil {
			t.Error("expected error for 10.0.0.1")
		}
	})

	t.Run("rejects private 192.168.x.x", func(t *testing.T) {
		if err := ValidateURL("http://192.168.1.1"); err == nil {
			t.Error("expected error for 192.168.1.1")
		}
	})

	t.Run("rejects 172.16-31.x.x", func(t *testing.T) {
		if err := ValidateURL("http://172.16.0.1"); err == nil {
			t.Error("expected error for 172.16.0.1")
		}
	})

	t.Run("rejects link-local 169.254.x.x", func(t *testing.T) {
		if err := ValidateURL("http://169.254.169.254"); err == nil {
			t.Error("expected error for 169.254.169.254 (IMDS)")
		}
	})

	t.Run("rejects IPv6 loopback", func(t *testing.T) {
		if err := ValidateURL("http://[::1]:8080"); err == nil {
			t.Error("expected error for ::1")
		}
	})

	t.Run("rejects IPv4-in-IPv6 loopback", func(t *testing.T) {
		if err := ValidateURL("http://[::ffff:127.0.0.1]"); err == nil {
			t.Error("expected error for ::ffff:127.0.0.1")
		}
	})

	t.Run("rejects malformed URL", func(t *testing.T) {
		if err := ValidateURL(":not-a-url"); err == nil {
			t.Error("expected error for malformed URL")
		}
	})
}
