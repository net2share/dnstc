package clientcfg

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

const urlPrefix = "dnst://"

var domainRegex = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?)+$`)

// Decode parses either form of a dnst:// URL and checks its values. Unknown
// parameters are ignored, and so are types this client can't run: the caller
// decides on those. Errors never contain the URL, which may hold secrets.
func Decode(rawURL string) (*ClientConfig, error) {
	rawURL = strings.TrimSpace(rawURL)
	if len(rawURL) < len(urlPrefix) || !strings.EqualFold(rawURL[:len(urlPrefix)], urlPrefix) {
		return nil, fmt.Errorf("the URL must start with %s", urlPrefix)
	}

	// Only the human-readable form has a "/" after the prefix (spec §2.2).
	payload := rawURL[len(urlPrefix):]
	decode := decodeJSON
	if strings.Contains(payload, "/") {
		decode = decodeReadable
	}
	cfg, err := decode(payload)
	if err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// decodeJSON parses <base64url(JSON)>.
func decodeJSON(payload string) (*ClientConfig, error) {
	data, err := decodeBase64(payload)
	if err != nil {
		return nil, fmt.Errorf("the URL is incomplete or damaged: %w", err)
	}
	var cfg ClientConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("the URL is incomplete or damaged: %w", err)
	}
	if cfg.Backend.PK == "" {
		cfg.Backend.PK = cfg.Backend.OldKey
	}
	return &cfg, nil
}

// decodeReadable parses <domain>/<transport>/<backend>?<params>#<tag>.
func decodeReadable(payload string) (*ClientConfig, error) {
	u, err := url.Parse(urlPrefix + payload)
	if err != nil {
		// Leave out the URL that url.Error quotes.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	path := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(path) != 2 {
		return nil, fmt.Errorf("invalid URL: expected %s<domain>/<transport>/<backend>", urlPrefix)
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("invalid URL parameters: %w", err)
	}

	cfg := &ClientConfig{
		Tag: u.Fragment,
		Transport: TransportConfig{
			Type:        path[0],
			Domain:      u.Host,
			PubKey:      params.Get("pubkey"),
			RecordType:  params.Get("record-type"),
			IdleTimeout: params.Get("idle-timeout"),
			KeepAlive:   params.Get("keepalive"),
		},
		Backend: BackendConfig{
			Type:     path[1],
			User:     params.Get("user"),
			Password: params.Get("password"),
			Method:   params.Get("method"),
		},
	}
	if v := params.Get("dnstt-compat"); v != "" {
		if cfg.Transport.DnsttCompat, err = strconv.ParseBool(v); err != nil {
			return nil, fmt.Errorf("dnstt-compat must be true or false")
		}
	}
	if v := params.Get("clientid-size"); v != "" {
		if cfg.Transport.ClientIDSize, err = strconv.Atoi(v); err != nil {
			return nil, fmt.Errorf("clientid-size must be a number")
		}
	}
	if v := params.Get("cert"); v != "" {
		der, err := decodeBase64(v)
		if err != nil {
			return nil, fmt.Errorf("invalid certificate: %w", err)
		}
		cfg.Transport.Cert = toPEM("CERTIFICATE", der)
	}
	if v := params.Get("pk"); v != "" {
		if cfg.Backend.PK, err = privateKeyPEM(v); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

// validate checks the values that end up in files and command lines.
func (c *ClientConfig) validate() error {
	tr, be := c.Transport, c.Backend
	if tr.Type == "" || be.Type == "" {
		return fmt.Errorf("the URL has no transport or backend type")
	}
	if len(tr.Domain) > 253 || !domainRegex.MatchString(tr.Domain) {
		return fmt.Errorf("invalid domain %q", tr.Domain)
	}
	if tr.PubKey != "" {
		if b, err := hex.DecodeString(tr.PubKey); err != nil || len(b) != 32 {
			return fmt.Errorf("the public key must be 64 hex characters")
		}
	}
	if tr.Cert != "" {
		block, _ := pem.Decode([]byte(tr.Cert))
		if block == nil || block.Type != "CERTIFICATE" {
			return fmt.Errorf("invalid certificate: not a PEM certificate")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return fmt.Errorf("invalid certificate: %w", err)
		}
	}
	if be.PK != "" {
		if _, err := ssh.ParsePrivateKey([]byte(be.PK)); err != nil {
			if isPassphraseError(err) {
				return fmt.Errorf("the SSH private key has a passphrase, which isn't supported")
			}
			return fmt.Errorf("invalid SSH private key: %w", err)
		}
	}
	return nil
}

// privateKeyPEM rebuilds the PEM file of a pk parameter. The parameter holds
// only the file's body, so the header is the one the key parses with.
func privateKeyPEM(pk string) (string, error) {
	body, err := decodeBase64(pk)
	if err != nil {
		return "", fmt.Errorf("invalid SSH private key: %w", err)
	}
	for _, blockType := range []string{"OPENSSH PRIVATE KEY", "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY"} {
		key := toPEM(blockType, body)
		if _, err := ssh.ParsePrivateKey([]byte(key)); err == nil || isPassphraseError(err) {
			return key, nil
		}
	}
	return "", fmt.Errorf("invalid SSH private key: unknown format")
}

func isPassphraseError(err error) bool {
	var missing *ssh.PassphraseMissingError
	return errors.As(err, &missing)
}

func toPEM(blockType string, body []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: body}))
}

// decodeBase64 decodes base64url, with or without padding.
func decodeBase64(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}
