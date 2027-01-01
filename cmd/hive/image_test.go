package main

import (
	"os"
	"strings"
	"testing"
)

// The image has nothing but what the last stage copies. Without this file, where Go
// looks for it, a worker in Docker trusts no certificate. The build itself stops if
// the file has no certificates.
func TestImageHasCertificateAuthorities(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	const file = "/etc/ssl/certs/ca-certificates.crt"
	build, image, ok := strings.Cut(string(b), "\nFROM scratch\n")
	if !ok || !strings.Contains(build, "\nRUN grep -q 'BEGIN CERTIFICATE' "+file+"\n") ||
		!strings.Contains(image, "\nCOPY --from=build "+file+" /etc/ssl/certs/\n") {
		t.Error("the image lacks the certificate authorities")
	}
}
