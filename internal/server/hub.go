package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"path/filepath"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/repository/file_repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type HubOptions struct {
	ConfigPath, KeysPath, Listen, DistDir string
	// InContainer allows a wildcard address: Docker publishes it on the tailnet only.
	InContainer bool
	// TrustedProxies is HIVE_TRUSTED_PROXIES: see entity.ParseProxies.
	TrustedProxies string
}

func NewAdmin(keysPath string) usecase.CredentialUsecase {
	return usecase.NewCredentialUsecase(repository.NewKeyRepository(keysPath))
}

func RunHub(ctx context.Context, o HubOptions) error {
	proxies, err := entity.ParseProxies(o.TrustedProxies)
	if err != nil {
		return fmt.Errorf("HIVE_TRUSTED_PROXIES: %w", err)
	}
	listen := o.Listen
	if listen == "" {
		ip, err := repository.TailnetAddress()
		if err != nil {
			return err
		}
		listen = netip.AddrPortFrom(ip, 11600).String()
	}
	if !o.InContainer {
		ap, err := netip.ParseAddrPort(listen)
		if err != nil || !entity.IsTailnet(ap.Addr()) {
			return fmt.Errorf("the hub only listens on a Tailscale address, not %q", listen)
		}
	}
	// The hub's own list, beside the keys; ConfigPath seeds and overrides it.
	path := filepath.Join(filepath.Dir(o.KeysPath), "models.yaml")
	cfg, err := repository.NewConfigRepository(path, o.ConfigPath)
	if err != nil {
		return fmt.Errorf("models: %w", err)
	}
	keys := repository.NewKeyRepository(o.KeysPath)
	if err := usecase.NewCredentialUsecase(keys).Init(); err != nil {
		return fmt.Errorf("keys: %w", err)
	}
	workers := repository.NewWorkerRepository()
	dir := filepath.Dir(o.KeysPath)
	adapters := file_repository.NewAdapterRepository(filepath.Join(dir, "adapters.json"))
	settings := file_repository.NewSettingsRepository(filepath.Join(dir, "settings.json"))
	routing := file_repository.NewRoutingRepository(filepath.Join(dir, "routing.json"))
	usage := usecase.NewUsageUsecase(file_repository.NewUsageRepository(filepath.Join(dir, "usage.json")), settings, nil)
	defer usage.Flush()
	go func() {
		for t := time.NewTicker(30 * time.Second); ; {
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
				usage.Flush()
			}
		}
	}()
	hub := usecase.NewHubUsecase(usecase.HubConfig{
		Keys: keys, Config: cfg, Workers: workers,
		Upstream: repository.NewUpstreamRepository(), Adapters: adapters, Routing: routing,
	})
	dashboard := usecase.NewDashboardUsecase(usecase.DashboardConfig{Keys: keys, Config: cfg, Workers: workers, AdapterRepo: adapters, SettingsRepo: settings, RoutingRepo: routing})
	join := usecase.NewJoinHiveUsecase(keys, dashboard, nil)
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	slog.Info("hub listening", "address", listen, "models", path)
	slog.Info("trusted proxies", "proxies", proxies)
	return serve(ctx, l, HubRoutes(handler.NewHubHandler(hub, usage, o.DistDir), handler.NewAdminHandler(hub, dashboard, usage, join, proxies...)))
}
