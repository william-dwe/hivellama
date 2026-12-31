package usecase

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// oneReply answers every request with a stream read from body.
type oneReply struct{ body io.ReadCloser }

func (u oneReply) Send(context.Context, string, string, string, []byte) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: u.body}, nil
}

func tryStream(body io.ReadCloser) (*http.Response, error) {
	u := NewHubUsecase(HubConfig{Upstream: oneReply{body}})
	res, _, err := u.try(context.Background(), chatPath, entity.Worker{}, "", nil, false)
	return res, err
}

func TestStreamIsHeldFor20SecondsByDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, w := io.Pipe()
		go io.WriteString(w, `data: {"choices":[{"delta":{"content":"","reasoning":"hmm"}}]}`+"\n")
		started := time.Now()
		res, err := tryStream(r)
		if held := time.Since(started); err != nil || held != 20*time.Second {
			t.Fatalf("held for %v: %v", held, err)
		}
		res.Body.Close()
	})
}

type closing struct {
	io.Reader
	closed bool
}

func (c *closing) Close() error { c.closed = true; return nil }

// The bubble also fails if the goroutine that reads the stream is left behind.
func TestFailedStreamIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := &closing{Reader: strings.NewReader("data: {\"choices\":[]}\n\ndata: [DONE]\n\n: more\n: and more\n")}
		if _, err := tryStream(body); err == nil || !body.closed {
			t.Errorf("error %v, closed %v", err, body.closed)
		}
	})
}
