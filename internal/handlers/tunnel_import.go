package handlers

import (
	"errors"
	"fmt"
	"os"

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

	files, err := saveImportedFiles(cc, tc)
	imported := false
	defer func() {
		if !imported {
			for _, f := range files {
				os.Remove(f)
			}
		}
	}()
	if err != nil {
		return err
	}

	// Validate
	cfg.Tunnels = append(cfg.Tunnels, *tc)
	if err := cfg.Validate(); err != nil {
		// Remove the just-added tunnel on validation failure
		cfg.Tunnels = cfg.Tunnels[:len(cfg.Tunnels)-1]
		return fmt.Errorf("validation failed: %w", err)
	}

	// Set as active if no active tunnel
	if cfg.Route.Active == "" {
		cfg.Route.Active = tag
	}

	if err := cfg.Save(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	imported = true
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
// generated one: a shared tag is a free-form label (spec §2.5).
func importTag(shared string, cfg *config.Config) string {
	tag := config.NormalizeTag(shared)
	if config.ValidateTag(tag) != nil || cfg.GetTunnelByTag(tag) != nil {
		return config.GenerateUniqueTag(cfg.Tunnels)
	}
	return tag
}

// importedTunnel maps a shared configuration to a tunnel, except for the
// certificate and key, which saveImportedFiles adds.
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

// saveImportedFiles writes the certificate and key of tc and sets their paths.
// Each file is new, so it never replaces one that is in use. It returns the
// files it created, also when it fails.
func saveImportedFiles(cc *clientcfg.ClientConfig, tc *config.TunnelConfig) (created []string, err error) {
	if err := config.EnsureDirs(); err != nil {
		return nil, fmt.Errorf("failed to create config directory: %w", err)
	}
	save := func(suffix, content string) (string, error) {
		f, err := os.CreateTemp(config.ConfigDir(), tc.Tag+"-*"+suffix) // mode 0600
		if err != nil {
			return "", err
		}
		created = append(created, f.Name())
		_, err = f.WriteString(content)
		return f.Name(), errors.Join(err, f.Close())
	}
	if tc.Transport == config.TransportSlipstream && cc.Transport.Cert != "" {
		path, err := save(".cert.pem", cc.Transport.Cert)
		if err != nil {
			return created, fmt.Errorf("failed to save certificate: %w", err)
		}
		tc.Slipstream = &config.SlipstreamConfig{Cert: path}
	}
	if tc.SSH != nil && cc.Backend.PK != "" {
		if tc.SSH.Key, err = save(".key.pem", cc.Backend.PK); err != nil {
			return created, fmt.Errorf("failed to save SSH key: %w", err)
		}
	}
	return created, nil
}
