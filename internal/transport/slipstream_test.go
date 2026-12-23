package transport

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/net2share/dnstc/internal/config"
)

// The plugin gets the certificate to pin, with the option syntax escaped.
func TestSIP003Cert(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.WriteFile(bin, nil, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DNSTC_SLIPSTREAM_PATH", bin)
	t.Setenv("DNSTC_SSLOCAL_PATH", bin)

	tc := &config.TunnelConfig{Transport: config.TransportSlipstream, Backend: config.BackendShadowsocks, Domain: "a.example.com",
		Shadowsocks: &config.ShadowsocksConfig{Server: "127.0.0.1:8388", Password: "-p"}}
	for cert, want := range map[string]string{
		"":              `domain=a.example.com;resolver=1.1.1.1:53;`,
		`C:\a;b=c.pem`:  `domain=a.example.com;resolver=1.1.1.1:53;cert=C:\\a\;b\=c.pem;`,
		"/x/s.cert.pem": `domain=a.example.com;resolver=1.1.1.1:53;cert=/x/s.cert.pem;`,
	} {
		tc.Slipstream = &config.SlipstreamConfig{Cert: cert}
		_, args, err := (&SlipstreamProvider{}).BuildArgs(tc, 1080, "1.1.1.1:53")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(args, "--password=-p") {
			t.Errorf("args = %q: sslocal takes a password with a dash only after =", args)
		}
		if i := slices.Index(args, "--plugin-opts"); i < 0 || args[i+1] != want {
			t.Errorf("args = %q, want plugin options %q", args, want)
		}
	}
}
