package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type HubOptions struct {
	ConfigPath, KeysPath, Listen, DistDir string
	// InContainer allows a wildcard address: Docker publishes it on the tailnet only.
	InContainer bool
}

func NewAdmin(keysPath string) usecase.AdminUsecase {
	return usecase.NewAdminUsecase(repository.NewKeyRepository(keysPath))
}

func RunHub(ctx context.Context, o HubOptions) error {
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
	cfg, err := repository.NewConfigRepository(o.ConfigPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	keys := repository.NewKeyRepository(o.KeysPath)
	if err := usecase.NewAdminUsecase(keys).Init(); err != nil {
		return fmt.Errorf("keys: %w", err)
	}
	hub := usecase.NewHubUsecase(usecase.HubConfig{
		Keys: keys, Config: cfg,
		Workers:  repository.NewWorkerRepository(),
		Upstream: repository.NewUpstreamRepository(),
	})
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	slog.Info("hub listening", "address", listen)
	return serve(ctx, l, HubRoutes(handler.NewHubHandler(hub, o.DistDir)))
}
