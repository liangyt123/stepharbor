package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"stepharbor/plugins/lean"
)

// Prewarm the existing advisory session using the same import prefix as
// proof attempts. Readiness is not a proof certificate. The application
// still uses the independent verifier for every successful proof.
func warmLeanSession(ctx context.Context, project *lean.Project) *lean.Session {
	start := time.Now()
	log.Printf("Lean diagnostic session: starting (project=%s)", project.Dir)
	session := lean.OpenSession(ctx, project.Dir, project.Lake)
	if session == nil {
		log.Printf("Lean diagnostic session: unavailable after %s; independent checks retained", time.Since(start))
		return nil
	}
	warm, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	log.Printf("Lean diagnostic session: initialized after %s; preloading Mathlib", time.Since(start))
	d, err := session.Diagnostics(warm, header+declaration("research_goal", "True", "trivial")+footer)
	if err != nil || !warmDiagnosticsReady(d) {
		session.Close()
		log.Printf("Lean diagnostic session: preload unavailable after %s (error=%v, missing or invalid readiness diagnostics); independent checks retained", time.Since(start), err)
		return nil
	}
	log.Printf("Lean diagnostic session: Mathlib ready after %s; advisory only, proofs independently checked", time.Since(start))
	return session
}

func warmDiagnosticsReady(d *lean.PublishedDiagnostics) bool {
	if d == nil || d.Version == nil {
		return false
	}
	seen := false
	for _, item := range d.Diagnostics {
		if item.Severity != 3 {
			return false
		}
		if item.Message == "'research_goal' does not depend on any axioms" {
			seen = true
		}
	}
	return seen
}

// The service owns one cached advisory session. The existing serial session
// lane protects all diagnostic calls and deletion; the Lean lane accounts
// for prewarming. No proof result is cached here.
type warmLeanCache struct {
	session atomic.Pointer[lean.Session]
	project *lean.Project
	stop    context.CancelFunc
	done    chan struct{}
}

// Check the same project identity used by durable proof bindings. Changes
// require a service restart; do not reuse a stale advisory environment.
func (cache *warmLeanCache) Get(ctx context.Context) (*lean.Session, error) {
	current, err := lean.OpenProject(cache.project.Dir)
	if err != nil || current.Identity != cache.project.Identity || current.Lake != cache.project.Lake {
		if err := cache.Delete(ctx); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("Lean project configuration changed or unavailable; restart math service")
	}
	return cache.session.Load(), nil
}

func (cache *warmLeanCache) Delete(ctx context.Context) error {
	_, err := resourceCall(ctx, "session", func() (struct{}, error) {
		if old := cache.session.Swap(nil); old != nil {
			old.Close()
		}
		return struct{}{}, nil
	})
	return err
}

// Close is called after the application has drained its workers.
func (cache *warmLeanCache) Close() {
	cache.stop()
	<-cache.done
	if old := cache.session.Swap(nil); old != nil {
		old.Close()
	}
}

func startWarmLeanCache(ctx context.Context, c Config, project *lean.Project) *warmLeanCache {
	life, stop := context.WithCancel(c.parallelContext(ctx))
	cache := &warmLeanCache{project: project, stop: stop, done: make(chan struct{})}
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP)
	warm := func() {
		if _, err := cache.Get(life); err != nil {
			log.Printf("Lean environment cache: %v", err)
			return
		}
		session, err := resourceCall(life, "lean", func() (*lean.Session, error) {
			return warmLeanSession(life, project), nil
		})
		if err != nil {
			log.Printf("Lean environment cache: preload interrupted: %v", err)
		}
		cache.session.Store(session)
	}
	warm()
	go func() {
		defer close(cache.done)
		defer signal.Stop(reload)
		for {
			select {
			case <-life.Done():
				return
			case <-reload:
				if err := cache.Delete(life); err != nil {
					log.Printf("Lean environment cache: deletion interrupted: %v", err)
					continue
				}
				log.Print("Lean environment cache: deleted; preloading a fresh session")
				warm()
			}
		}
	}()
	log.Printf("Lean environment cache: operator reload via kill -HUP %d", os.Getpid())
	return cache
}
