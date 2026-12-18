package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

func localIPs() []net.IP {
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok && ip.IP.IsPrivate() {
			ips = append(ips, ip.IP)
		}
	}
	return ips
}

// Use a self-signed leaf only for initial setup. Never replace an existing key.
func certificates(cfg config) (tls.Certificate, error) {
	cert, key := cfg.Cert, cfg.Key
	if cert == "" && key == "" {
		cert = filepath.Join(cfg.Data, "server.crt")
		key = filepath.Join(cfg.Data, "server.key")
		_, ce := os.Stat(cert)
		_, ke := os.Stat(key)
		if os.IsNotExist(ce) && os.IsNotExist(ke) {
			if err := createPair(cert, key); err != nil {
				return tls.Certificate{}, err
			}
		}
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err == nil {
		fmt.Printf("TLS SHA-256 %X\n", sha256.Sum256(pair.Certificate[0]))
	}
	return pair, err
}

func createPair(cert, key string) error {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		return e
	}
	serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return e
	}
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "LAN Chat"}, DNSNames: []string{"localhost"}, IPAddresses: localIPs(), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, e := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if e != nil {
		return e
	}
	raw, e := x509.MarshalPKCS8PrivateKey(k)
	if e != nil {
		return e
	}
	if e = writeNew(key, "PRIVATE KEY", raw); e != nil {
		return e
	}
	return writeNew(cert, "CERTIFICATE", der)
}
func writeNew(name, kind string, data []byte) error {
	f, e := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	return pem.Encode(f, &pem.Block{Type: kind, Bytes: data})
}
