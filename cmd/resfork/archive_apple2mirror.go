package main

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Both Apple II connectors use the same public mirror by default. This gate
// keeps their combined requests to one host serial and at least two seconds apart.
type apple2MirrorGate struct {
	slot   chan struct{}
	last   time.Time
	lastRT *archiveRuntime
}

var apple2MirrorGates = struct {
	sync.Mutex
	hosts map[string]*apple2MirrorGate
}{hosts: make(map[string]*apple2MirrorGate)}

func isApple2MirrorConnector(id string) bool {
	return id == connectorApple2Docs || id == connectorApple2Diskware
}

func (rt *archiveRuntime) acquireApple2Mirror(ctx context.Context, target *url.URL) (func(), error) {
	port := target.Port()
	if port == "" {
		port = "443"
	}
	key := strings.ToLower(target.Hostname()) + ":" + port
	apple2MirrorGates.Lock()
	g := apple2MirrorGates.hosts[key]
	if g == nil {
		g = &apple2MirrorGate{slot: make(chan struct{}, 1)}
		g.slot <- struct{}{}
		apple2MirrorGates.hosts[key] = g
	}
	apple2MirrorGates.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-g.slot:
	}
	if g.lastRT != nil && g.lastRT != rt {
		spacing := apple2DiskwareMinSpacing
		if rt.spacing() > spacing {
			spacing = rt.spacing()
		}
		elapsed := g.lastRT.now().Sub(g.last)
		if elapsed < spacing {
			if err := rt.sleep(ctx, spacing-elapsed); err != nil {
				g.slot <- struct{}{}
				return nil, err
			}
		}
	}
	return func() {
		g.last = rt.now()
		g.lastRT = rt
		g.slot <- struct{}{}
	}, nil
}
