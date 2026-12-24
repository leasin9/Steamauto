package tlsutil

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DetectPublicIP tries public IP echo endpoints, falling back to local outbound IP.
func DetectPublicIP() string {
	endpoints := []string{
		"https://api.ipify.org",
		"https://ifconfig.me/ip",
		"https://ipinfo.io/ip",
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for _, ep := range endpoints {
		resp, err := client.Get(ep)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
		_ = resp.Body.Close()
		ipStr := strings.TrimSpace(string(body))
		if ip := net.ParseIP(ipStr); ip != nil {
			return ip.String()
		}
	}
	if conn, err := net.DialTimeout("udp", "8.8.8.8:80", 2*time.Second); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
			return addr.IP.String()
		}
	}
	return "127.0.0.1"
}

// EnsureCertificate loads a custom TLS cert if provided, otherwise generates and
// persists a self-signed ECDSA P-256 certificate with IP SANs (including publicIP).
func EnsureCertificate(certDir, customCert, customKey, publicIP string) (tls.Certificate, string, string, error) {
	if customCert != "" && customKey != "" {
		cert, err := tls.LoadX509KeyPair(customCert, customKey)
		if err != nil {
			return tls.Certificate{}, "", "", fmt.Errorf("load custom tls cert: %w", err)
		}
		return cert, customCert, customKey, nil
	}

	if err := os.MkdirAll(certDir, 0o700); err != nil {
		return tls.Certificate{}, "", "", err
	}
	certPath := filepath.Join(certDir, "server.crt")
	keyPath := filepath.Join(certDir, "server.key")

	if cert, ok := loadValidSelfSigned(certPath, keyPath, publicIP); ok {
		return cert, certPath, keyPath, nil
	}

	cert, err := generateSelfSigned(certPath, keyPath, publicIP)
	if err != nil {
		return tls.Certificate{}, "", "", err
	}
	return cert, certPath, keyPath, nil
}

func loadValidSelfSigned(certPath, keyPath, publicIP string) (tls.Certificate, bool) {
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return tls.Certificate{}, false
	}
	if len(cert.Certificate) == 0 {
		return tls.Certificate{}, false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, false
	}
	// Regenerate if expiring within 30 days.
	if time.Until(leaf.NotAfter) < 30*24*time.Hour {
		return tls.Certificate{}, false
	}
	// Ensure publicIP is in SANs if provided.
	if ip := net.ParseIP(publicIP); ip != nil {
		found := false
		for _, sanIP := range leaf.IPAddresses {
			if sanIP.Equal(ip) {
				found = true
				break
			}
		}
		if !found {
			return tls.Certificate{}, false
		}
	}
	return cert, true
}

func generateSelfSigned(certPath, keyPath, publicIP string) (tls.Certificate, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}

	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}

	ips := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	if ip := net.ParseIP(publicIP); ip != nil {
		ips = append(ips, ip)
	}

	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   publicIP,
			Organization: []string{"Steamauto Console"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           ips,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}

	return tls.X509KeyPair(certPEM, keyPEM)
}
