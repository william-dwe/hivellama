package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
	"github.com/william-dwe/hivellama/internal/errorlist"
)

const (
	chatPath = "/v1/chat/completions"
	// How long before a worker that could not describe a model is asked again.
	detailsRetry = 5 * time.Minute
)

func (u *HubUsecaseImpl) adapters() entity.Adapters {
	if u.Adapters == nil {
		return entity.Adapters{}
	}
	a, err := u.Adapters.Load()
	if err != nil {
		slog.Warn("adapters not read", "error", err)
	}
	return a
}

// Adapters is what the admin page edits.
func (u *DashboardUsecaseImpl) Adapters() (entity.Adapters, error) { return u.AdapterRepo.Load() }

func (u *DashboardUsecaseImpl) SaveAdapters(a entity.Adapters, source string) error {
	invalid := func(why string, v ...any) error {
		return fmt.Errorf("%w: "+why, append([]any{errorlist.ErrInvalidAdapter}, v...)...)
	}
	models := u.Config.Models()
	chat := func(list []string) error {
		for i, name := range list {
			j := slices.IndexFunc(models, named(name))
			if j < 0 || models[j].Type != entity.TypeChat {
				return invalid("%q is not a chat model", name)
			}
			if slices.Contains(list[:i], name) {
				return invalid("%q is listed twice", name)
			}
		}
		return nil
	}
	if a.Combos == nil {
		a.Combos = []entity.Combo{}
	}
	if a.Vision.Models == nil {
		a.Vision.Models = []string{}
	}
	seen := map[string]bool{}
	for _, c := range a.Combos {
		name := entity.CanonicalName(c.Name)
		switch {
		case !entity.ValidModelName(c.Name):
			return invalid("combo name %q", c.Name)
		case seen[name]:
			return invalid("combo %q is listed twice", c.Name)
		case slices.ContainsFunc(models, named(c.Name)):
			return invalid("%q is already a model's name", c.Name)
		case c.Strategy != entity.StrategyFallback && c.Strategy != entity.StrategyRoundRobin:
			return invalid("strategy must be fallback or round_robin")
		case len(c.Models) == 0:
			return invalid("combo %q has no models", c.Name)
		}
		seen[name] = true
		if err := chat(c.Models); err != nil {
			return err
		}
	}
	if err := chat(a.Vision.Models); err != nil {
		return err
	}
	if err := u.AdapterRepo.Save(a); err != nil {
		return err
	}
	slog.Info("adapters saved", "combos", len(a.Combos), "vision", a.Vision.Enabled, "from", source)
	return nil
}

// details returns what is known about a model and, when nothing is, how to ask
// a worker that has it. Workers from before this answer 404 and stay unknown.
func (u *HubUsecaseImpl) details(m entity.Model) (known *entity.ModelDetails, ask func(context.Context) *entity.ModelDetails) {
	name := entity.CanonicalName(m.Name)
	workers := u.candidates(m)
	var size uint64
	if len(workers) > 0 {
		size, _ = workers[0].InstalledSize(m.Name)
	}
	now := u.Now()

	u.mu.Lock()
	defer u.mu.Unlock()
	k := u.known[name]
	// A different size means the model was downloaded again.
	if len(workers) == 0 || k.size == size && (k.details != nil || now.Sub(k.asked) < detailsRetry) {
		return k.details, nil
	}
	u.known[name] = knownModel{size: size, asked: now, details: k.details}
	worker := workers[0]
	return k.details, func(ctx context.Context) *entity.ModelDetails {
		keys, err := u.Keys.Load()
		if err != nil {
			return k.details
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, _ := json.Marshal(map[string]string{"model": m.Name})
		res, err := u.Upstream.Send(ctx, "http://"+worker.Address, "/hive/show", keys.Workers[worker.Name], body)
		if err != nil {
			return k.details
		}
		defer res.Body.Close()
		var d entity.ModelDetails
		if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&d) != nil {
			return k.details
		}
		u.mu.Lock()
		defer u.mu.Unlock()
		u.known[name] = knownModel{size: size, asked: now, details: &d}
		return &d
	}
}

// hasImages reports whether a chat request carries an image.
func hasImages(body []byte) bool {
	var req struct {
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	for _, m := range req.Messages {
		var parts []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(m.Content, &parts) != nil {
			continue // plain text
		}
		for _, p := range parts {
			if p.Type == "image_url" || p.Type == "input_image" || p.Type == "image" {
				return true
			}
		}
	}
	return false
}

// plan lists the models to try for a request, in order: the one asked for, a
// combo's members, or the vision adapter's when none of those can see.
func (u *HubUsecaseImpl) plan(ctx context.Context, path, model string, body []byte) []string {
	a := u.adapters()
	names := []string{model}
	if i := slices.IndexFunc(a.Combos, func(c entity.Combo) bool {
		return entity.CanonicalName(c.Name) == entity.CanonicalName(model)
	}); i >= 0 && path == chatPath {
		c := a.Combos[i]
		names = slices.Clone(c.Models)
		if c.Strategy == entity.StrategyRoundRobin && len(names) > 1 {
			u.mu.Lock()
			turn := u.turns[c.Name] % len(names)
			u.turns[c.Name]++
			u.mu.Unlock()
			names = append(names[turn:], names[:turn]...)
		}
	}
	if path != chatPath || !a.Vision.Enabled || len(a.Vision.Models) == 0 || !hasImages(body) {
		return names
	}
	// Models that can see, or that nobody has described yet, keep the request.
	var able []string
	for _, name := range names {
		m, err := u.find(path, name)
		if err != nil {
			continue
		}
		d, ask := u.details(m)
		if ask != nil {
			d = ask(ctx)
		}
		if d == nil || slices.Contains(d.Capabilities, "vision") {
			able = append(able, name)
		}
	}
	if len(able) > 0 {
		return able
	}
	return slices.Clone(a.Vision.Models)
}

// withModel is the request addressed to another model.
func withModel(body []byte, model string) ([]byte, error) {
	var req map[string]json.RawMessage
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	req["model"], _ = json.Marshal(model)
	return json.Marshal(req)
}
