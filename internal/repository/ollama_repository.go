package repository

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// OllamaRepository is the worker's view of its local Ollama.
type OllamaRepository interface {
	Version(ctx context.Context) (string, error)
	Installed(ctx context.Context) ([]entity.InstalledModel, error)
	Loaded(ctx context.Context) ([]string, error)
	Pull(ctx context.Context, model string, progress func(status string, done, total uint64)) error
	KeepLoaded(ctx context.Context, model string, t entity.ModelType) error
	Show(ctx context.Context, model string) (entity.ModelDetails, error)
	// ModelFile is where Ollama says it keeps a downloaded model, or "".
	ModelFile(ctx context.Context, model string) (string, error)
	// Delete unloads a model and removes it from disk.
	Delete(ctx context.Context, model string) error
}

type OllamaRepositoryImpl struct {
	base   string
	client *http.Client
}

func NewOllamaRepository(base string) *OllamaRepositoryImpl {
	return &OllamaRepositoryImpl{base: base, client: NewHTTPClient(0)}
}

func (r *OllamaRepositoryImpl) call(ctx context.Context, method, path string, in any) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, body)
	if err != nil {
		return nil, err
	}
	res, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		res.Body.Close()
		return nil, fmt.Errorf("ollama %s: %s: %s", path, res.Status, bytes.TrimSpace(msg))
	}
	return res, nil
}

func (r *OllamaRepositoryImpl) get(ctx context.Context, path string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := r.call(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(out)
}

func (r *OllamaRepositoryImpl) Version(ctx context.Context) (string, error) {
	var out struct{ Version string }
	err := r.get(ctx, "/api/version", &out)
	return out.Version, err
}

func (r *OllamaRepositoryImpl) Installed(ctx context.Context) ([]entity.InstalledModel, error) {
	var out struct{ Models []entity.InstalledModel }
	err := r.get(ctx, "/api/tags", &out)
	return out.Models, err
}

func (r *OllamaRepositoryImpl) Loaded(ctx context.Context) ([]string, error) {
	var out struct{ Models []struct{ Name string } }
	if err := r.get(ctx, "/api/ps", &out); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(out.Models))
	for _, m := range out.Models {
		names = append(names, m.Name)
	}
	return names, nil
}

func (r *OllamaRepositoryImpl) Pull(ctx context.Context, model string, progress func(status string, done, total uint64)) error {
	res, err := r.call(ctx, http.MethodPost, "/api/pull", map[string]any{"model": model})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	last := ""
	for sc.Scan() {
		var line struct {
			Status, Error    string
			Total, Completed uint64
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		if line.Error != "" {
			return errors.New(line.Error)
		}
		last = line.Status
		progress(line.Status, line.Completed, line.Total)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if last != "success" {
		return fmt.Errorf("download ended early at %q", last)
	}
	return nil
}

func (r *OllamaRepositoryImpl) KeepLoaded(ctx context.Context, model string, t entity.ModelType) error {
	path, in := "/api/generate", map[string]any{"model": model, "keep_alive": -1}
	if t == entity.TypeEmbedding {
		path, in["input"] = "/api/embed", "warm"
	}
	res, err := r.call(ctx, http.MethodPost, path, in)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, err = io.Copy(io.Discard, res.Body)
	return err
}

func (r *OllamaRepositoryImpl) Delete(ctx context.Context, model string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	// A model kept loaded would otherwise stay in memory. Which call unloads it
	// depends on its type, which is no longer known; failing is harmless.
	for _, path := range []string{"/api/generate", "/api/embed"} {
		if res, err := r.call(ctx, http.MethodPost, path, map[string]any{"model": model, "keep_alive": 0}); err == nil {
			res.Body.Close()
			break
		}
	}
	res, err := r.call(ctx, http.MethodDelete, "/api/delete", map[string]any{"model": model})
	if err != nil {
		return err
	}
	return res.Body.Close()
}

func (r *OllamaRepositoryImpl) ModelFile(ctx context.Context, model string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := r.call(ctx, http.MethodPost, "/api/show", map[string]any{"model": model})
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct{ Modelfile string }
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	for _, line := range strings.Split(out.Modelfile, "\n") {
		if file, ok := strings.CutPrefix(line, "FROM "); ok {
			if file = strings.Trim(strings.TrimSpace(file), `"`); strings.HasPrefix(file, "/") {
				return file, nil
			}
		}
	}
	return "", nil
}

func (r *OllamaRepositoryImpl) Show(ctx context.Context, model string) (entity.ModelDetails, error) {
	var d entity.ModelDetails
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := r.call(ctx, http.MethodPost, "/api/show", map[string]any{"model": model})
	if err != nil {
		return d, err
	}
	defer res.Body.Close()
	var out struct {
		Details struct {
			Family        string `json:"family"`
			ParameterSize string `json:"parameter_size"`
			Quantization  string `json:"quantization_level"`
		} `json:"details"`
		Capabilities []string       `json:"capabilities"`
		ModelInfo    map[string]any `json:"model_info"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return d, err
	}
	d.Family, d.ParameterSize, d.Quantization = out.Details.Family, out.Details.ParameterSize, out.Details.Quantization
	d.Capabilities = out.Capabilities
	// The key carries the architecture, such as "llama.context_length".
	for k, v := range out.ModelInfo {
		if n, ok := v.(float64); ok && strings.HasSuffix(k, ".context_length") {
			d.ContextLength = int(n)
		}
	}
	return d, nil
}
