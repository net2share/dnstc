package handlers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/net2share/dnstc/internal/actions"
	"github.com/net2share/dnstc/internal/config"
)

const (
	testPubkey = "ab3f00112233445566778899aabbccddeeff00112233445566778899aabbccc8"
	// A throwaway ed25519 key, as the pk parameter carries it.
	testPK = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZWQyNTUxOQAAACCgrBbdeH4RlbukM5YyKJiw1x5SW8zeKRzEzXEVa84FGQAAAIiz3nEws95xMAAAAAtzc2gtZWQyNTUxOQAAACCgrBbdeH4RlbukM5YyKJiw1x5SW8zeKRzEzXEVa84FGQAAAECQHU56ykYYsJ3De3fbzmVhViD1Uu_aKF_glvhbL4SVE6CsFt14fhGVu6QzljIomLDXHlJbzN4pHMTNcRVrzgUZAAAAAAECAwQF"
	// A throwaway self-signed certificate, as the cert parameter carries it.
	testCert = "MIIBhTCCASugAwIBAgIUaSvNtVbsDGvWC0utZWN_6ODK6i4wCgYIKoZIzj0EAwIwGDEWMBQGA1UEAwwNYS5leGFtcGxlLmNvbTAeFw0yNjEyMjMyMzIzNDhaFw0zNjEyMjAyMzIzNDhaMBgxFjAUBgNVBAMMDWEuZXhhbXBsZS5jb20wWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAARdKHPf41aQpCFmtEsvEVIAiDHQpgjIpCWi1QuTn7TDgiBHGmUwQ4RguTawSl7tYlTB4xEjHR_i_vu005onT14Po1MwUTAdBgNVHQ4EFgQUEmOSR30giF3zzJxjR6K7vJnTEJkwHwYDVR0jBBgwFoAUEmOSR30giF3zzJxjR6K7vJnTEJkwDwYDVR0TAQH_BAUwAwEB_zAKBggqhkjOPQQDAgNIADBFAiA5jUF_Eiqh1MbF3egALUF6_RG0shUNI2jG0bh1GdFubgIhAL9Dnjgylr70p_ZE467ZfFtFCcDh3NnE7NgUNFyJyLeY"
)

// importURL imports a URL into the config on disk, as the CLI does.
func importURL(t *testing.T, url string) (*config.Config, error) {
	t.Helper()
	ctx := &actions.Context{Args: []string{url}, Values: map[string]any{}, Output: NewTUIOutput()}
	err := HandleTunnelImport(ctx)
	cfg, loadErr := config.LoadOrDefault()
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	return cfg, err
}

func useTempHome(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())    // macOS
	t.Setenv("APPDATA", t.TempDir()) // Windows
	return config.ConfigDir()
}

func TestImport(t *testing.T) {
	dir := useTempHome(t)

	cfg, err := importURL(t, "dnst://t.example.com/dnstt/socks?pubkey="+testPubkey+"&user=foo&password=bar#my-tunnel")
	if err != nil {
		t.Fatal(err)
	}
	tc := cfg.GetTunnelByTag("my-tunnel")
	if tc == nil || cfg.Route.Active != "my-tunnel" || tc.Domain != "t.example.com" || tc.Port == 0 ||
		tc.DNSTT.Pubkey != testPubkey || *tc.SOCKS != (config.SOCKSConfig{User: "foo", Password: "bar"}) {
		t.Fatalf("dnstt/socks: %+v", tc)
	}

	cfg, err = importURL(t, "dnst://a.example.com/slipstream/ssh?user=u&cert="+testCert+"&pk="+testPK+"#Slip_SSH")
	if err != nil {
		t.Fatal(err)
	}
	tc = cfg.GetTunnelByTag("slip-ssh")
	if tc == nil || tc.SSH.User != "u" ||
		filepath.Dir(tc.SSH.Key) != dir || filepath.Dir(tc.Slipstream.Cert) != dir {
		t.Fatalf("slipstream/ssh: %+v", tc)
	}
	for path, start := range map[string]string{
		tc.SSH.Key:         "-----BEGIN OPENSSH PRIVATE KEY-----",
		tc.Slipstream.Cert: "-----BEGIN CERTIFICATE-----",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(data), start) {
			t.Errorf("%s: content %.40q", path, data)
		}
	}
	if info, err := os.Stat(tc.SSH.Key); err != nil || info.Mode() != 0600 {
		t.Errorf("key file: %v, %v, want mode 0600", info, err)
	}

	cfg, err = importURL(t, "dnst://a.example.com/slipstream/shadowsocks?password=p#ss1")
	if err != nil {
		t.Fatal(err)
	}
	if tc = cfg.GetTunnelByTag("ss1"); tc == nil || tc.Shadowsocks.Password != "p" || tc.Shadowsocks.Method != "aes-256-gcm" {
		t.Fatalf("slipstream/shadowsocks: %+v", tc)
	}
	if cfg.Route.Active != "my-tunnel" {
		t.Errorf("a later import changed the active tunnel to %s", cfg.Route.Active)
	}
}

// A shared tag is a free-form label: one that can't name a tunnel here is
// replaced, and never becomes part of a path.
func TestImportTag(t *testing.T) {
	dir := useTempHome(t)
	for i, tag := range []string{"taken", "taken", "", "%D8%AA%D9%88%D9%86%D9%84", "..%2F..%2Fescaped", "a%2Fb", "x"} {
		cfg, err := importURL(t, "dnst://a.example.com/slipstream/socks?cert="+testCert+"#"+tag)
		if err != nil {
			t.Fatalf("tag %q: %v", tag, err)
		}
		if len(cfg.Tunnels) != i+1 {
			t.Fatalf("tag %q: %d tunnels, want %d", tag, len(cfg.Tunnels), i+1)
		}
		if got := filepath.Dir(cfg.Tunnels[i].Slipstream.Cert); got != dir {
			t.Errorf("tag %q: certificate saved in %s", tag, got)
		}
	}
}

// A URL that can't be imported leaves no tunnel or file behind.
func TestImportRejects(t *testing.T) {
	dir := useTempHome(t)
	for want, url := range map[string]string{
		`the "vaydns" transport`:      "dnst://t.example.com/vaydns/socks?pubkey=" + testPubkey,
		`the "masterdns" transport`:   "dnst://t.example.com/masterdns/socks?mkey=ab",
		`the "custom" backend`:        "dnst://t.example.com/slipstream/custom",
		"does not support shadowsock": "dnst://t.example.com/dnstt/shadowsocks?password=p&pubkey=" + testPubkey,
		"pubkey is required":          "dnst://t.example.com/dnstt/socks",
		"ssh.user is required":        "dnst://t.example.com/slipstream/ssh?cert=" + testCert + "&pk=" + testPK,
		"ssh.password or ssh.key":     "dnst://t.example.com/slipstream/ssh?user=u&cert=" + testCert,
		"shadowsocks.password":        "dnst://t.example.com/slipstream/shadowsocks",
		"invalid shadowsocks method":  "dnst://t.example.com/slipstream/shadowsocks?password=p&method=rc4",
		"failed to decode URL":        "dnst://t.example.com/slipstream",
	} {
		if _, err := importURL(t, url); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v, want %q", err, want)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("rejected imports left %v", entries)
	}
}

const sshURL = "dnst://a.example.com/slipstream/ssh?user=u&cert=" + testCert + "&pk=" + testPK + "#foo"

// A config that can't be read is kept by every command that changes it.
func TestUnreadableConfigIsKept(t *testing.T) {
	useTempHome(t)
	if err := config.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	const broken = `{"tunnels":[],}`
	if err := os.WriteFile(config.Path(), []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	add := map[string]any{"transport": "slipstream", "backend": "socks", "domain": "a.example.com"}
	for name, err := range map[string]error{
		"import": HandleTunnelImport(&actions.Context{Args: []string{sshURL}, Values: map[string]any{}, Output: NewTUIOutput()}),
		"add":    HandleTunnelAdd(&actions.Context{Values: add, Output: NewTUIOutput()}),
		"port":   HandleConfigGatewayPort(&actions.Context{Values: map[string]any{"port": 18080}, Output: NewTUIOutput()}),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if data, _ := os.ReadFile(config.Path()); string(data) != broken {
		t.Errorf("the config was replaced: %s", data)
	}
}

// Importing never changes a file that is already there, such as the key of a
// renamed tunnel or one the user made.
func TestImportKeepsExistingFiles(t *testing.T) {
	dir := useTempHome(t)
	cfg, err := importURL(t, sshURL)
	if err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dir, "foo.key.pem")
	if err := os.WriteFile(mine, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg.Tunnels[0].Tag, cfg.Route.Active = "renamed", "renamed"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	if cfg, err = importURL(t, sshURL); err != nil {
		t.Fatal(err)
	}
	if a, b := cfg.Tunnels[0], cfg.Tunnels[1]; b.Tag != "foo" || a.SSH.Key == b.SSH.Key || a.Slipstream.Cert == b.Slipstream.Cert {
		t.Errorf("%s uses %s and %s, %s uses %s and %s", a.Tag, a.SSH.Key, a.Slipstream.Cert, b.Tag, b.SSH.Key, b.Slipstream.Cert)
	}
	if data, _ := os.ReadFile(mine); string(data) != "mine" {
		t.Errorf("the user's file now has %q", data)
	}
}

// An import that fails while saving removes its own files, and no others.
func TestFailedSaveLeavesNoFiles(t *testing.T) {
	dir := useTempHome(t)
	// Saving fails because the path is a directory.
	if err := os.MkdirAll(config.Path(), 0750); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(dir, "foo.key.pem")
	if err := os.WriteFile(mine, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := &actions.Context{Args: []string{sshURL}, Values: map[string]any{}, Output: NewTUIOutput(), Config: config.Default()}
	if err := HandleTunnelImport(ctx); err == nil {
		t.Fatal("no error")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.pem")); len(left) != 1 || left[0] != mine {
		t.Errorf("left %v, want only %s", left, mine)
	}
}
