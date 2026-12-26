package ext

import (
	sdk "aiapigo/sdk/go"
	"context"
	"encoding/json"
	"sync"
	"time"
)

type Extension interface {
	Invoke(context.Context, sdk.Request) (json.RawMessage, error)
}
type Local func(context.Context, sdk.Request) (json.RawMessage, error)

func (f Local) Invoke(ctx context.Context, r sdk.Request) (out json.RawMessage, err error) {
	defer func() {
		if recover() != nil {
			out = nil
			err = ErrRemote
		}
	}()
	return f(ctx, r)
}

type circuit struct {
	sync.Mutex
	n, fail       int
	calls         map[string]int
	window, until time.Time
	probe         bool
}

var gates sync.Map

func isolate(ctx context.Context, name string, c sdk.Capability, fn func(context.Context) (json.RawMessage, error)) (out json.RawMessage, err error) {
	item, _ := gates.LoadOrStore(name, &circuit{calls: map[string]int{}})
	g := item.(*circuit)
	g.Lock()
	now := time.Now()
	if g.n >= 16 || g.calls[c.Type] >= 8 || now.Before(g.until) || g.probe {
		g.Unlock()
		return nil, ErrBusy
	}
	probe := !g.until.IsZero()
	g.probe = probe
	g.n++
	g.calls[c.Type]++
	g.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.Timeout)*time.Millisecond)
	defer cancel()
	defer func() {
		if recover() != nil {
			err = ErrRemote
			out = nil
		}
		g.Lock()
		defer g.Unlock()
		g.n--
		g.calls[c.Type]--
		if probe {
			g.probe = false
		}
		if err == nil {
			g.fail = 0
			if probe {
				g.until = time.Time{}
			}
			return
		}
		now := time.Now()
		if now.Sub(g.window) > 30*time.Second {
			g.window = now
			g.fail = 0
		}
		g.fail++
		if probe || g.fail >= 5 {
			g.until = now.Add(30 * time.Second)
		}
	}()
	return fn(ctx)
}
