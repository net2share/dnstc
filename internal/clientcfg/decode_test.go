package clientcfg

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const pubkey = "ab3f00112233445566778899aabbccddeeff00112233445566778899aabbccc8"

var b64 = base64.RawURLEncoding.EncodeToString

func jsonURL(json string) string { return urlPrefix + b64([]byte(json)) }

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func testCert(t *testing.T) *pem.Block {
	t.Helper()
	key := must[*ecdsa.PrivateKey](t)(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "a.example.com"}, NotAfter: time.Now().Add(time.Hour)}
	return &pem.Block{Type: "CERTIFICATE", Bytes: must[[]byte](t)(x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key))}
}

// Both forms of the same configuration give the same result.
func TestDecodeForms(t *testing.T) {
	tests := []struct {
		name, readable, json string
		want                 ClientConfig
	}{
		{"dnstt socks",
			"dnst://t.example.com/dnstt/socks?pubkey=" + pubkey + "#my-tunnel",
			`{"tag":"my-tunnel","transport":{"type":"dnstt","domain":"t.example.com","pubkey":"` + pubkey + `"},"backend":{"type":"socks"}}`,
			ClientConfig{Tag: "my-tunnel", Transport: TransportConfig{Type: "dnstt", Domain: "t.example.com", PubKey: pubkey}, Backend: BackendConfig{Type: "socks"}}},
		{"vaydns with every setting",
			"dnst://t.example.com/vaydns/socks?pubkey=" + pubkey + "&record-type=txt&dnstt-compat=true&clientid-size=2&idle-timeout=60s&keepalive=10s&user=foo&password=bar#my-tunnel",
			`{"tag":"my-tunnel","transport":{"type":"vaydns","domain":"t.example.com","pubkey":"` + pubkey + `","record_type":"txt","dnstt_compat":true,"clientid_size":2,"idle_timeout":"60s","keepalive":"10s"},"backend":{"type":"socks","user":"foo","password":"bar"}}`,
			ClientConfig{Tag: "my-tunnel",
				Transport: TransportConfig{Type: "vaydns", Domain: "t.example.com", PubKey: pubkey, RecordType: "txt", DnsttCompat: true, ClientIDSize: 2, IdleTimeout: "60s", KeepAlive: "10s"},
				Backend:   BackendConfig{Type: "socks", User: "foo", Password: "bar"}}},
		{"no parameters, no tag",
			"dnst://a.example.com/slipstream/socks",
			`{"transport":{"type":"slipstream","domain":"a.example.com"},"backend":{"type":"socks"}}`,
			ClientConfig{Transport: TransportConfig{Type: "slipstream", Domain: "a.example.com"}, Backend: BackendConfig{Type: "socks"}}},
		{"special characters",
			"dnst://t.example.com/dnstt/ssh?pubkey=" + pubkey + "&user=tunnel&password=p%40ss%20w%26rd%2B%3D%23%3F%2F%25%C3%A9#my%20t%C3%BCnnel",
			`{"tag":"my tünnel","transport":{"type":"dnstt","domain":"t.example.com","pubkey":"` + pubkey + `"},"backend":{"type":"ssh","user":"tunnel","password":"p@ss w&rd+=#?/%é"}}`,
			ClientConfig{Tag: "my tünnel", Transport: TransportConfig{Type: "dnstt", Domain: "t.example.com", PubKey: pubkey},
				Backend: BackendConfig{Type: "ssh", User: "tunnel", Password: "p@ss w&rd+=#?/%é"}}},
		{"unknown fields",
			"dnst://t.example.com/masterdns/custom?mkey=abcd&encryption=5&new-setting=1#x",
			`{"v":9,"tag":"x","new":[1],"transport":{"type":"masterdns","domain":"t.example.com","mkey":"abcd","encryption":5},"backend":{"type":"custom","new":{}}}`,
			ClientConfig{Tag: "x", Transport: TransportConfig{Type: "masterdns", Domain: "t.example.com"}, Backend: BackendConfig{Type: "custom"}}},
	}
	for _, tt := range tests {
		for form, u := range map[string]string{
			"readable":   tt.readable,
			"json":       jsonURL(tt.json),
			"pasted":     "  " + tt.readable + "\n",
			"upper case": "DNST" + strings.TrimPrefix(tt.readable, "dnst"),
			"padded":     urlPrefix + base64.URLEncoding.EncodeToString([]byte(tt.json)),
		} {
			t.Run(tt.name+"/"+form, func(t *testing.T) {
				if got := must[*ClientConfig](t)(Decode(u)); *got != tt.want {
					t.Errorf("got  %+v\nwant %+v", *got, tt.want)
				}
			})
		}
	}
}

func TestDecodeCertificate(t *testing.T) {
	block := testCert(t)
	want := string(pem.EncodeToMemory(block))
	for _, u := range []string{
		"dnst://a.example.com/slipstream/socks?cert=" + b64(block.Bytes),
		jsonURL(`{"transport":{"type":"slipstream","domain":"a.example.com","cert":"` + strings.ReplaceAll(want, "\n", `\n`) + `"},"backend":{"type":"socks"}}`),
	} {
		if got := must[*ClientConfig](t)(Decode(u)); got.Transport.Cert != want {
			t.Errorf("cert = %q, want %q", got.Transport.Cert, want)
		}
	}
}

// dnstm v0.7 shares the server's whole certificate file. Only the first
// certificate is kept, never a private key.
func TestDecodeCertificateFile(t *testing.T) {
	leaf, ca := string(pem.EncodeToMemory(testCert(t))), string(pem.EncodeToMemory(testCert(t)))
	key := toPEM("PRIVATE KEY", []byte("secret"))
	for name, file := range map[string]string{"key first": key + leaf, "key last": leaf + key, "chain": leaf + ca} {
		got := must[*ClientConfig](t)(Decode(jsonURL(`{"v":1,"transport":{"type":"slipstream","domain":"a.example.com.","cert":"` + strings.ReplaceAll(file, "\n", `\n`) + `"},"backend":{"type":"socks"}}`)))
		if got.Transport.Cert != leaf {
			t.Errorf("%s: cert = %q, want only the first certificate", name, got.Transport.Cert)
		}
		if got.Transport.Domain != "a.example.com" {
			t.Errorf("domain = %q, want no trailing dot", got.Transport.Domain)
		}
	}
}

// A pk parameter has only the body of the key file, so the kind of key has
// to be found again. The JSON form has the file as it is.
func TestDecodePrivateKey(t *testing.T) {
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey := must[*rsa.PrivateKey](t)(rsa.GenerateKey(rand.Reader, 2048))
	ecKey := must[*ecdsa.PrivateKey](t)(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	blocks := map[string]*pem.Block{
		"openssh": must[*pem.Block](t)(ssh.MarshalPrivateKey(edKey, "")),
		"pkcs8":   {Type: "PRIVATE KEY", Bytes: must[[]byte](t)(x509.MarshalPKCS8PrivateKey(rsaKey))},
		"pkcs1":   {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)},
		"ec":      {Type: "EC PRIVATE KEY", Bytes: must[[]byte](t)(x509.MarshalECPrivateKey(ecKey))},
	}
	for name, block := range blocks {
		want := string(pem.EncodeToMemory(block))
		inJSON := func(field string) string {
			return jsonURL(`{"transport":{"type":"slipstream","domain":"a.example.com"},"backend":{"type":"ssh","user":"u","` + field + `":"` + strings.ReplaceAll(want, "\n", `\n`) + `"}}`)
		}
		for form, u := range map[string]string{
			"readable":   "dnst://a.example.com/slipstream/ssh?user=u&pk=" + b64(block.Bytes),
			"json":       inJSON("pk"),
			"dnstm v0.7": inJSON("key"),
		} {
			t.Run(name+"/"+form, func(t *testing.T) {
				if got := must[*ClientConfig](t)(Decode(u)); got.Backend.PK != want {
					t.Errorf("pk = %q, want %q", got.Backend.PK, want)
				}
			})
		}
	}

	// openssl puts the curve's parameters before an EC key.
	want := string(pem.EncodeToMemory(blocks["ec"]))
	file := strings.ReplaceAll(toPEM("EC PARAMETERS", []byte{6, 1, 1})+want, "\n", `\n`)
	got := must[*ClientConfig](t)(Decode(jsonURL(`{"v":1,"transport":{"type":"slipstream","domain":"a.example.com"},"backend":{"type":"ssh","user":"u","key":"` + file + `"}}`)))
	if got.Backend.PK != want {
		t.Errorf("pk = %q, want only the key", got.Backend.PK)
	}

	locked := must[*pem.Block](t)(ssh.MarshalPrivateKeyWithPassphrase(edKey, "", []byte("secret")))
	if _, err := Decode("dnst://a.example.com/slipstream/ssh?user=u&pk=" + b64(locked.Bytes)); err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Errorf("key with a passphrase: %v", err)
	}
}

func TestDecodeErrors(t *testing.T) {
	const base = "dnst://t.example.com/dnstt/socks?password=hunter2"
	tests := map[string]string{
		"empty":                "",
		"other scheme":         "https://t.example.com/dnstt/socks",
		"old prefix":           "dnstm://e30",
		"no payload":           "dnst://",
		"cut off":              jsonURL(`{"tag":"x","transport":{"type":"dns`),
		"not base64":           "dnst://t.example.com",
		"empty object":         jsonURL(`{}`),
		"no backend":           "dnst://t.example.com/dnstt?password=hunter2",
		"extra path":           "dnst://t.example.com/dnstt/socks/x?password=hunter2",
		"no domain":            "dnst:///dnstt/socks?password=hunter2",
		"port":                 "dnst://t.example.com:53/dnstt/socks?password=hunter2",
		"domain is an option":  "dnst://-doh/dnstt/socks",
		"domain adds options":  jsonURL(`{"transport":{"type":"slipstream","domain":"a.com;resolver=9.9.9.9"},"backend":{"type":"socks"}}`),
		"bad escape":           base + "%zz",
		"secret in bad escape": "dnst://t.example.com/dnstt/socks?password=ab%hunter2",
		"control characters":   base + "&user=u%1b%5b2J",
		"control in password":  "dnst://t.example.com/dnstt/socks?password=hunter2%07",
		"not UTF-8":            "dnst://t.example.com/dnstt/socks?password=hunter2%e9",
		"control in method":    base + "&method=x%0ay",
		"bad escape in tag":    base + "#%zz",
		"pubkey not hex":       base + "&pubkey=" + strings.Repeat("z", 64),
		"pubkey too short":     base + "&pubkey=abcd",
		"dnstt-compat":         base + "&dnstt-compat=maybe",
		"clientid-size":        base + "&clientid-size=two",
		"cert not base64":      base + "&cert=!!",
		"cert not DER":         base + "&cert=AAAA",
		"cert not PEM in JSON": jsonURL(`{"transport":{"type":"slipstream","domain":"a.com","cert":"x"},"backend":{"type":"socks"}}`),
		// Go parses this block, but not its own encoding of it.
		"cert that can't be re-encoded": jsonURL(`{"transport":{"type":"slipstream","domain":"a.com","cert":"-----BEGIN CERTIFICATE-----\n\r-----END Proc-Type: 4\t\r\n\n-----END CERTIFICATE-----\n"},"backend":{"type":"socks"}}`),
		"pk not a key":                  base + "&pk=AAAA",
		"pk not PEM in JSON":            jsonURL(`{"transport":{"type":"slipstream","domain":"a.com"},"backend":{"type":"ssh","pk":"x"}}`),
	}
	for name, u := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Decode(u)
			if err == nil {
				t.Fatal("accepted")
			}
			if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("the error shows the password: %v", err)
			}
		})
	}
}
