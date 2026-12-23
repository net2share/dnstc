// Package clientcfg reads the dnst:// URLs that servers share, as defined by
// dnst-url-spec v1.0 (https://github.com/net2share/dnst-url-spec).
package clientcfg

// ClientConfig is the JSON object of the spec's base64-JSON form (§3.2).
// Certificates and keys are PEM strings.
type ClientConfig struct {
	Tag       string          `json:"tag"`
	Transport TransportConfig `json:"transport"`
	Backend   BackendConfig   `json:"backend"`
}

// TransportConfig describes the DNS transport layer.
type TransportConfig struct {
	Type   string `json:"type"`
	Domain string `json:"domain"`
	PubKey string `json:"pubkey"` // 64-char hex (dnstt, vaydns)
	Cert   string `json:"cert"`   // PEM certificate (slipstream)

	// VayDNS settings the client must match.
	RecordType   string `json:"record_type"`
	DnsttCompat  bool   `json:"dnstt_compat"`
	ClientIDSize int    `json:"clientid_size"`
	IdleTimeout  string `json:"idle_timeout"`
	KeepAlive    string `json:"keepalive"`
}

// BackendConfig describes the backend service behind the tunnel.
type BackendConfig struct {
	Type     string `json:"type"`
	User     string `json:"user"`     // socks, ssh
	Password string `json:"password"` // socks, ssh, shadowsocks
	PK       string `json:"pk"`       // ssh: PEM private key
	Method   string `json:"method"`   // shadowsocks

	// OldKey is the private key in URLs from dnstm v0.7 and older.
	OldKey string `json:"key"`
}
