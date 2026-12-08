package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
	"github.com/liangyt123/stepharbor/plugins/lean"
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

// Project identity belongs to the proof binding, not the cache implementation.
func checkWarmProject(ctx context.Context, project *lean.Project, sessions *cache.Reader[struct{}, *lean.Session]) error {
	current, err := lean.OpenProject(project.Dir)
	if err != nil || current.Identity != project.Identity || current.Lake != project.Lake {
		if err := sessions.Delete(ctx, struct{}{}); err != nil {
			return err
		}
		return fmt.Errorf("Lean project configuration changed or unavailable; restart math service")
	}
	return nil
}

// Only the application-specific import prefix, readiness and operator signal
// belong here. Cache admission, ownership, invalidation and disposal belong
// to plugins/cache.Reader.
func startWarmLeanSession(ctx context.Context, c Config, project *lean.Project) (*cache.Reader[struct{}, *lean.Session], func()) {
	life, stop := context.WithCancel(c.parallelContext(ctx))
	sessions := cache.BindReader(cache.ReadPolicy[struct{}, *lean.Session]{
		Release: (*lean.Session).Close,
		Load: func(ctx context.Context, _ struct{}) (*lean.Session, error) {
			session, err := resourceCall(ctx, "lean", func() (*lean.Session, error) {
				session := warmLeanSession(ctx, project)
				if session == nil {
					return nil, fmt.Errorf("Lean session preload failed")
				}
				return session, nil
			})
			if err != nil && session != nil {
				session.Close()
			}
			return session, err
		},
	})
	done := make(chan struct{})
	reload := make(chan os.Signal, 1)
	signal.Notify(reload, syscall.SIGHUP)
	warm := func() {
		if err := checkWarmProject(life, project, sessions); err != nil {
			log.Printf("Lean environment cache: %v", err)
			return
		}
		err := sessions.Load(life, struct{}{})
		if err != nil {
			log.Printf("Lean environment cache: preload unavailable: %v", err)
		}
	}
	warm()
	go func() {
		defer close(done)
		defer signal.Stop(reload)
		for {
			select {
			case <-life.Done():
				return
			case <-reload:
				if err := sessions.Delete(life, struct{}{}); err != nil {
					log.Printf("Lean environment cache: deletion interrupted: %v", err)
					continue
				}
				log.Print("Lean environment cache: deleted; preloading a fresh session")
				warm()
			}
		}
	}()
	log.Printf("Lean environment cache: operator reload via kill -HUP %d", os.Getpid())
	return sessions, func() { stop(); <-done; sessions.Close() }
}
