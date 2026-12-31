package entity

import "time"

// JoinLifetime is how long a device may wait to be approved and collect its key.
const JoinLifetime = 10 * time.Minute

// JoinHive is a device asking to become a worker.
type JoinHive struct {
	Code    string    `json:"code"` // names the request on the dashboard; fetches nothing
	Name    string    `json:"name"`
	Address string    `json:"address"` // where it asked from
	Expires time.Time `json:"expires_at"`
	// Replaces: a worker of that name exists, and approving ends its key.
	Replaces bool `json:"replaces"`
	Approved bool `json:"approved"`
}
