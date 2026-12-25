// Command stackarche backs up and restores Docker projects through a web page.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Seven64/stackarche/internal/docker"
	"github.com/Seven64/stackarche/internal/engine"
	"github.com/Seven64/stackarche/internal/helpercmd"
	"github.com/Seven64/stackarche/internal/server"
	"github.com/Seven64/stackarche/internal/store"
	"github.com/Seven64/stackarche/web"
)

// version is set at build time.
var version = "dev"

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	log.SetFlags(log.LstdFlags)
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "internal":
		os.Exit(helpercmd.Run(os.Args[2:]))
	case "healthcheck":
		err = healthcheck()
	case "reset-password":
		err = resetPassword()
	case "version":
		fmt.Println(version)
	default:
		err = fmt.Errorf("unknown command %q (serve, reset-password, version)", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func dataDir() string { return env("STACKARCHE_DATA", "/data") }
func useHTTPS() bool  { return env("STACKARCHE_HTTPS", "false") == "true" }
func port() string    { return env("STACKARCHE_PORT", "8787") }

func serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(dataDir())
	if err != nil {
		return err
	}
	defer db.Close()
	d, err := docker.New(os.Getenv("DOCKER_HOST"))
	if err != nil {
		return err
	}
	e, err := engine.New(ctx, d, db)
	if err != nil {
		return err
	}
	if err := e.Start(ctx); err != nil {
		return err
	}
	ui, err := fs.Sub(web.Dist, "dist")
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              ":" + port(),
		Handler:           server.New(e, db, version, useHTTPS()).Handler(ui),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	fail := make(chan error, 1)
	go func() {
		if !useHTTPS() {
			log.Printf("StackArche %s listens on http://0.0.0.0:%s", version, port())
			fail <- srv.ListenAndServe()
			return
		}
		cert, key, err := certificate(filepath.Join(dataDir(), "tls"))
		if err != nil {
			fail <- err
			return
		}
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		log.Printf("StackArche %s listens on https://0.0.0.0:%s", version, port())
		fail <- srv.ListenAndServeTLS(cert, key)
	}()
	select {
	case err := <-fail:
		return err
	case <-ctx.Done():
	}
	log.Print("stopping; halted containers are started again")
	e.Shutdown(100 * time.Second)
	end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(end); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func healthcheck() error {
	scheme := "http"
	if useHTTPS() {
		scheme = "https"
	}
	// Only the local process is asked, so its self-made certificate is fine.
	c := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	res, err := c.Get(scheme + "://127.0.0.1:" + port() + "/healthz")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	return nil
}

func resetPassword() error {
	db, err := store.Open(dataDir())
	if err != nil {
		return err
	}
	defer db.Close()
	user, password, err := server.ResetPassword(db)
	if err != nil {
		return err
	}
	fmt.Printf("User:         %s\nNew password: %s\n", user, password)
	return nil
}

// certificate returns the files in dir and creates a self-signed pair if none
// is there. Own certificates can be placed under the same names.
func certificate(dir string) (cert, key string, err error) {
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := os.Stat(cert); err == nil {
		return cert, key, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return "", "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "StackArche"}, DNSNames: []string{"stackarche", "localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return "", "", err
	}
	if err := os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), 0o600); err != nil {
		return "", "", err
	}
	return cert, key, os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}
