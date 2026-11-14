package redact

import "testing"

func TestFingerprint(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		want   string
	}{
		{name: "empty", secret: "", want: "e3b0c44298fc"},
		{name: "known secret", secret: "secret", want: "2bb80d537b1d"},
		{name: "same secret", secret: "secret", want: "2bb80d537b1d"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Fingerprint(tt.secret); got != tt.want {
				t.Errorf("Fingerprint() = %q, want %q", got, tt.want)
			}
			if len(tt.want) != 12 {
				t.Errorf("test fingerprint length = %d, want 12", len(tt.want))
			}
		})
	}
}

func TestMask(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		want   string
	}{
		{name: "long secret", secret: "abcdefghijkl", want: "abcd...ijkl"},
		{name: "unicode secret", secret: "密码密码密码密码密码", want: "密码密码...密码密码"},
		{name: "eight characters", secret: "abcdefgh", want: "[redacted]"},
		{name: "short secret", secret: "abc", want: "[redacted]"},
		{name: "empty", secret: "", want: "[redacted]"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Mask(tt.secret); got != tt.want {
				t.Errorf("Mask() = %q, want %q", got, tt.want)
			}
			if got := Mask(tt.secret); got == tt.secret && tt.secret != "" {
				t.Errorf("Mask() exposed the complete secret")
			}
		})
	}
}

func FuzzMaskDoesNotExposeSecret(f *testing.F) {
	for _, secret := range []string{"", "a", "abcdefgh", "abcdefghi", "abcdefghijkl", "密码密码密码密码密码"} {
		f.Add(secret)
	}

	f.Fuzz(func(t *testing.T, secret string) {
		if got := Mask(secret); secret != "" && got == secret {
			t.Fatalf("Mask() exposed the complete secret")
		}
	})
}
