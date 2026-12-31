package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// HubRepository is the worker's view of the hub.
type HubRepository interface {
	Checkin(ctx context.Context, r entity.Report) (entity.CheckinReply, error)
}

type HubRepositoryImpl struct {
	base, key string
	client    *http.Client
}

func NewHubRepository(base, key string) *HubRepositoryImpl {
	return &HubRepositoryImpl{base: base, key: key, client: NewHTTPClient(8 * time.Second)}
}

func (r *HubRepositoryImpl) Checkin(ctx context.Context, rep entity.Report) (entity.CheckinReply, error) {
	var reply entity.CheckinReply
	b, err := json.Marshal(rep)
	if err != nil {
		return reply, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+"/hive/checkin", bytes.NewReader(b))
	if err != nil {
		return reply, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.key)
	res, err := r.client.Do(req)
	if err != nil {
		return reply, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return reply, fmt.Errorf("hub refused the check-in: %s", res.Status)
	}
	return reply, json.NewDecoder(res.Body).Decode(&reply)
}
