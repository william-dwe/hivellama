package server

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
	"github.com/william-dwe/hivellama/internal/handler"
	"github.com/william-dwe/hivellama/internal/repository"
	"github.com/william-dwe/hivellama/internal/usecase"
)

type WorkerOptions struct {
	Name, HubURL, Key string
	// OllamaURL is empty when Hivellama runs its own Ollama in RuntimeDir.
	OllamaURL, RuntimeDir string
	// Address overrides Tailscale detection, for containers without the CLI.
	Address           string
	Port, ManagedPort uint16
	Limits            entity.Limits
	// DedicatedOllama says that OllamaURL serves Hivellama only.
	DedicatedOllama bool
	KeepUnused      time.Duration // negative: never delete models

	listen func(network, address string) (net.Listener, error) // for tests; nil: net.Listen
}

// CheckOllamaURL accepts only a loopback Ollama and returns its port.
func CheckOllamaURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" && u.Port() != "" && u.Path == "" {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && ip.IsLoopback() {
			return u.Port(), nil
		}
	}
	return "", fmt.Errorf("Ollama URL must look like http://127.0.0.1:11434, not %q", raw)
}

// CheckHubURL refuses a hub that is not in the tailnet. Its name may have other
// addresses too: NewHubRepository never connects to those.
func CheckHubURL(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		*u != (url.URL{Scheme: u.Scheme, Host: u.Host}) {
		return fmt.Errorf("hub URL must look like http://<hub>:11600 or https://<hub>, not %q", raw)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", u.Hostname())
	if err != nil {
		return fmt.Errorf("hub: %w", err)
	}
	for _, ip := range ips {
		if entity.IsTailnet(ip) {
			return nil
		}
	}
	return fmt.Errorf("hub %s is not a Tailscale address", u.Hostname())
}

// CheckHub tries the hub the way a worker will connect to it, but without a key.
// ./hive runs it before it asks for a key, which may replace the one in use.
func CheckHub(ctx context.Context, raw string) error {
	if err := CheckHubURL(ctx, raw); err != nil {
		return err
	}
	return repository.NewHubRepository(raw, "", entity.IsTailnet).Reach(ctx)
}

// workerAddress is the tailnet address the worker listens on.
func workerAddress(override string) (netip.Addr, error) {
	if override == "" {
		return repository.TailnetAddress()
	}
	ip, err := netip.ParseAddr(override)
	if err != nil || !entity.IsTailnet(ip) {
		return ip, fmt.Errorf("%q is not a Tailscale address", override)
	}
	return ip, nil
}

func RunWorker(ctx context.Context, o WorkerOptions) error {
	if err := CheckHubURL(ctx, o.HubURL); err != nil {
		return err
	}
	ip, err := workerAddress(o.Address)
	if err != nil {
		return err
	}
	console := repository.NewConsole(os.Stderr)
	log.SetOutput(console) // slog writes through it, so log lines don't cut the progress line
	// Ollama outlives ctx too, so that requests in progress can finish.
	ollamaCtx, stopOllama := context.WithCancel(context.Background())
	var ollamaExited <-chan error
	modelsDir := ""
	owns := o.OllamaURL == "" || o.DedicatedOllama
	defer func() {
		stopOllama()
		if ollamaExited != nil {
			<-ollamaExited
		}
	}()
	if o.OllamaURL == "" {
		rt := repository.NewRuntimeRepository(o.RuntimeDir, console)
		startCtx, cancel := context.WithCancel(ollamaCtx)
		release := context.AfterFunc(ctx, cancel) // Ctrl+C during start-up
		ollamaExited, err = rt.Start(startCtx, int(o.ManagedPort), o.Limits.MaxParallel)
		release()
		if err != nil {
			cancel()
			return err
		}
		modelsDir = rt.ModelsDir()
		o.OllamaURL = fmt.Sprintf("http://127.0.0.1:%d", o.ManagedPort)
	}
	port, err := CheckOllamaURL(o.OllamaURL)
	if err != nil {
		return err
	}
	host := repository.NewHostRepository(modelsDir)
	if why := host.Exposure(ctx, port); why != "" {
		return fmt.Errorf("%w: %s. Make Ollama listen on 127.0.0.1 only", errorlist.ErrExposed, why)
	}
	addr := netip.AddrPortFrom(ip, o.Port).String()
	worker := usecase.NewWorkerUsecase(usecase.WorkerConfig{
		Name: o.Name, Address: addr, Key: o.Key, OllamaURL: o.OllamaURL, OllamaPort: port, Limits: o.Limits,
		OwnsOllama: owns, KeepUnused: o.KeepUnused,
		Ollama:   repository.NewOllamaRepository(o.OllamaURL),
		Hub:      repository.NewHubRepository(o.HubURL, o.Key, entity.IsTailnet),
		Host:     host,
		Upstream: repository.NewUpstreamRepository(),
		Console:  console,
	})
	if o.listen == nil {
		o.listen = net.Listen
	}
	l, err := o.listen("tcp", addr)
	if err != nil {
		return err
	}
	slog.Info("worker listening", "name", o.Name, "address", addr, "hub", o.HubURL)
	return work(ctx, worker, l, ollamaExited)
}

// work serves and checks in until ctx ends, or the server or Ollama stops.
func work(ctx context.Context, worker usecase.WorkerUsecase, l net.Listener, ollamaExited <-chan error) error {
	// The server outlives ctx until the hub has been told to stop sending work.
	srvCtx, stop := context.WithCancel(context.Background())
	defer stop()
	served := make(chan error, 1)
	go func() { served <- serve(srvCtx, l, WorkerRoutes(handler.NewWorkerHandler(worker))) }()

	// Nothing may write to the terminal after the worker has exited.
	defer worker.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	tick := time.NewTicker(entity.CheckinInterval)
	defer tick.Stop()
	for {
		if err := worker.Sync(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("check-in failed", "error", err)
		}
		select {
		case <-tick.C:
		case err := <-ollamaExited:
			_ = worker.Drain(ctx)
			return fmt.Errorf("Ollama stopped: %v", err)
		case err := <-served:
			return err
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := worker.Drain(c); err != nil {
				slog.Warn("could not tell the hub we are stopping", "error", err)
			}
			stop()
			return <-served
		}
	}
}
