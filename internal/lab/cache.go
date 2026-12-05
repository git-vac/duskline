package lab

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	sourceDatabase  = "database"
	sourceCacheHit  = "cache_hit"
	sourceCacheMiss = "cache_miss"
)

type cacheKey struct {
	run   string
	scope Scope
}

type cacheEntry struct {
	loadedAt time.Time
	until    time.Time
}

type grantCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[cacheKey]cacheEntry
}

func newGrantCache(ttl time.Duration) *grantCache {
	return &grantCache{ttl: ttl, entries: make(map[cacheKey]cacheEntry)}
}

func (c *grantCache) lookup(key cacheKey, now time.Time) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || now.Before(entry.loadedAt) {
		return cacheEntry{}, false
	}
	if !now.Before(entry.until) {
		delete(c.entries, key)
		return cacheEntry{}, false
	}
	return entry, true
}

func (c *grantCache) store(key cacheKey, entry cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if prior, exists := c.entries[key]; !exists || entry.loadedAt.After(prior.loadedAt) {
		c.entries[key] = entry
	}
}

// authorize is shared by ordinary execution and the unrelated-tenant control.
// The cache holds positive decisions only. A miss takes the normal database lock.
func (w Worker) authorize(ctx context.Context, tx pgx.Tx, run string, scope Scope) (grantDecision, *cacheEntry, error) {
	if w.cache == nil {
		decision, err := lockAndCheckGrant(ctx, tx, run, scope)
		return decision, nil, err
	}
	now, simulated, err := authorizationTime(ctx, tx, run)
	if err != nil {
		return grantDecision{}, nil, err
	}
	if hit, ok := w.cache.lookup(cacheKey{run: run, scope: scope}, now); ok {
		return grantDecision{outcome: "valid", checkedAt: now, simulatedAt: simulated,
			source: sourceCacheHit, cacheUntil: &hit.until}, nil, nil
	}
	decision, err := lockAndCheckGrant(ctx, tx, run, scope)
	decision.source = sourceCacheMiss
	if err != nil || decision.outcome != "valid" {
		return decision, nil, err
	}
	until := decision.checkedAt.Add(w.cache.ttl)
	if decision.expiresAt.Before(until) {
		until = decision.expiresAt
	}
	decision.cacheUntil = &until
	return decision, &cacheEntry{loadedAt: decision.checkedAt, until: until}, nil
}

type CacheEvidence struct {
	Worker     string     `json:"worker"`
	Tenant     string     `json:"tenant"`
	Source     string     `json:"source"`
	CacheUntil *time.Time `json:"cache_until,omitempty"`
}

func (w Worker) cacheEvidence(scope Scope, decision grantDecision) *CacheEvidence {
	if w.name == "" {
		return nil
	}
	return &CacheEvidence{Worker: w.name, Tenant: scope.Tenant, Source: decision.source, CacheUntil: decision.cacheUntil}
}

func (w Worker) probeScope(ctx context.Context, run, job string, scope Scope, cause int64) (int64, error) {
	var seq int64
	err := transact(ctx, w.DB, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		decision, _, err := w.authorize(ctx, tx, run, scope)
		if err != nil {
			return err
		}
		event := runEvent(run, job, "worker", "scope_probe", decision.outcome, &cause)
		event.Principal, event.SimulatedAt, event.Cache = scope.Principal, decision.simulatedAt, w.cacheEvidence(scope, decision)
		seq, err = record(ctx, tx, event)
		return err
	})
	return seq, err
}
