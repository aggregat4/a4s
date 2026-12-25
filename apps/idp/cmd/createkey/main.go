// Command createkey makes the RSA key pair that the OpenID Provider signs ID
// tokens with. It never replaces an existing file.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"os"
)

func main() {
	private := flag.String("private", "private.pem", "Output file for private key")
	public := flag.String("public", "public.pem", "Output file for public key")
	flag.Parse()
	if err := createKeyPair(*private, *public); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func createKeyPair(privatePath, publicPath string) error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	err = writePEM(privatePath, 0o600, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key))
	if err != nil {
		return err
	}
	err = writePEM(publicPath, 0o644, "RSA PUBLIC KEY", x509.MarshalPKCS1PublicKey(&key.PublicKey))
	if err != nil {
		_ = os.Remove(privatePath) // Half a pair would be in the way next time.
	}
	return err
}

// writePEM writes a new file, and fails if there is one already.
func writePEM(path string, mode os.FileMode, blockType string, der []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if err := pem.Encode(file, &pem.Block{Type: blockType, Bytes: der}); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
