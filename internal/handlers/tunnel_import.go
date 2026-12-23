package handlers

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/net2share/dnstc/internal/actions"
	"github.com/net2share/dnstc/internal/clientcfg"
	"github.com/net2share/dnstc/internal/config"
	"github.com/net2share/dnstc/internal/port"
)

func init() {
	actions.SetHandler(actions.ActionTunnelImport, HandleTunnelImport)
}

// HandleTunnelImport imports a tunnel from a dnst:// URL.
func HandleTunnelImport(ctx *actions.Context) error {
	cfg, err := loadOrNewConfig(ctx)
	if err != nil {
		return err
	}

	url := ctx.GetString("url")
	// Also accept URL as first positional argument
	if url == "" && ctx.HasArg(0) {
		url = ctx.GetArg(0)
	}
	if url == "" {
		return fmt.Errorf("URL is required")
	}

	cc, err := clientcfg.Decode(url)
	if err != nil {
		return fmt.Errorf("failed to decode URL: %w", err)
	}

	// Auto-assign port
	localPort, err := port.GetAvailable()
	if err != nil {
		return fmt.Errorf("failed to find available port: %w", err)
	}

	tc, err := importedTunnel(cc, importTag(cc.Tag, cfg), localPort)
	if err != nil {
		return err
	}
	tag := tc.Tag

	// Validate
	cfg.Tunnels = append(cfg.Tunnels, *tc)
	if err := cfg.Validate(); err != nil {
		// Remove the just-added tunnel on validation failure
		cfg.Tunnels = cfg.Tunnels[:len(cfg.Tunnels)-1]
		return fmt.Errorf("validation failed: %w", err)
	}

	// Only a valid tunnel gets its files written
	if err := saveImportedFiles(cc, tc); err != nil {
		removeImportedFiles(tc)
		cfg.Tunnels = cfg.Tunnels[:len(cfg.Tunnels)-1]
		return err
	}

	// Set as active if no active tunnel
	if cfg.Route.Active == "" {
		cfg.Route.Active = tag
	}

	if err := cfg.Save(); err != nil {
		removeImportedFiles(tc)
		return fmt.Errorf("failed to save config: %w", err)
	}
	NotifyDaemonReload()

	ctx.Output.Success(fmt.Sprintf("Tunnel '%s' imported!", tag))
	ctx.Output.Status(fmt.Sprintf("Transport: %s", config.GetTransportTypeDisplayName(tc.Transport)))
	ctx.Output.Status(fmt.Sprintf("Backend: %s", config.GetBackendTypeDisplayName(tc.Backend)))
	ctx.Output.Status(fmt.Sprintf("Domain: %s", tc.Domain))
	ctx.Output.Status(fmt.Sprintf("Local port: %d", localPort))

	if tc.SOCKS != nil {
		ctx.Output.Status(fmt.Sprintf("SOCKS login (set it in your app): %s", tc.SOCKS.Login()))
	}

	if cfg.Route.Active == tag {
		ctx.Output.Info("Set as active tunnel")
	}

	return nil
}

// importTag returns the shared tag if it can name a new tunnel here, or a
// generated one: a shared tag is a free-form label (spec §2.5). A tag whose
// files belong to another tunnel, such as a renamed one, is taken too.
func importTag(shared string, cfg *config.Config) string {
	tag := config.NormalizeTag(shared)
	if config.ValidateTag(tag) != nil || cfg.GetTunnelByTag(tag) != nil || filesInUse(tag, cfg) {
		return config.GenerateUniqueTag(cfg.Tunnels)
	}
	return tag
}

func certPath(tag string) string { return filepath.Join(config.ConfigDir(), tag+".cert.pem") }
func keyPath(tag string) string  { return filepath.Join(config.ConfigDir(), tag+".key.pem") }

func filesInUse(tag string, cfg *config.Config) bool {
	for _, t := range cfg.Tunnels {
		if (t.Slipstream != nil && t.Slipstream.Cert == certPath(tag)) || (t.SSH != nil && t.SSH.Key == keyPath(tag)) {
			return true
		}
	}
	return false
}

// importedTunnel maps a shared configuration to a tunnel. The certificate and
// key paths it sets are written by saveImportedFiles.
func importedTunnel(cc *clientcfg.ClientConfig, tag string, localPort int) (*config.TunnelConfig, error) {
	tc := &config.TunnelConfig{
		Tag:       tag,
		Transport: config.TransportType(cc.Transport.Type),
		Backend:   config.BackendType(cc.Backend.Type),
		Domain:    cc.Transport.Domain,
		Port:      localPort,
	}

	switch tc.Transport {
	case config.TransportSlipstream:
		if cc.Transport.Cert != "" {
			tc.Slipstream = &config.SlipstreamConfig{Cert: certPath(tag)}
		}
	case config.TransportDNSTT:
		tc.DNSTT = &config.DNSTTConfig{Pubkey: cc.Transport.PubKey}
	default:
		return nil, fmt.Errorf("dnstc does not support the %q transport", cc.Transport.Type)
	}

	switch tc.Backend {
	case config.BackendSOCKS:
		if cc.Backend.User != "" {
			tc.SOCKS = &config.SOCKSConfig{User: cc.Backend.User, Password: cc.Backend.Password}
		}
	case config.BackendSSH:
		tc.SSH = &config.SSHConfig{User: cc.Backend.User, Password: cc.Backend.Password}
		if cc.Backend.PK != "" {
			tc.SSH.Key = keyPath(tag)
		}
	case config.BackendShadowsocks:
		method := cc.Backend.Method
		if method == "" {
			method = "aes-256-gcm"
		}
		tc.Shadowsocks = &config.ShadowsocksConfig{
			Server:   "127.0.0.1:8388", // unused: slipstream carries the traffic
			Password: cc.Backend.Password,
			Method:   method,
		}
	default:
		return nil, fmt.Errorf("dnstc does not support the %q backend", cc.Backend.Type)
	}
	return tc, nil
}

// saveImportedFiles writes the certificate and key that tc refers to.
func saveImportedFiles(cc *clientcfg.ClientConfig, tc *config.TunnelConfig) error {
	if err := config.EnsureDirs(); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	if tc.Slipstream != nil {
		if err := os.WriteFile(tc.Slipstream.Cert, []byte(cc.Transport.Cert), 0644); err != nil {
			return fmt.Errorf("failed to save certificate: %w", err)
		}
	}
	if tc.SSH != nil && tc.SSH.Key != "" {
		// A leftover file would keep its own permissions.
		if err := os.Remove(tc.SSH.Key); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to replace SSH key: %w", err)
		}
		if err := os.WriteFile(tc.SSH.Key, []byte(cc.Backend.PK), 0600); err != nil {
			return fmt.Errorf("failed to save SSH key: %w", err)
		}
	}
	return nil
}

// removeImportedFiles undoes saveImportedFiles after a failed import.
func removeImportedFiles(tc *config.TunnelConfig) {
	if tc.Slipstream != nil {
		os.Remove(tc.Slipstream.Cert)
	}
	if tc.SSH != nil && tc.SSH.Key != "" {
		os.Remove(tc.SSH.Key)
	}
}
