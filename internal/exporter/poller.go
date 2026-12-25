package exporter

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

var ERR_POLLER_CLOSED = errors.New("metrics poller is closed")

type PollerConfig struct {
	Interval       time.Duration
	IdleTimeout    time.Duration
	CaptureTimeout time.Duration
	DemandDriven   bool
	OnCapture      func(Snapshot)
}

type Poller struct {
	store   *Store
	capture CaptureFunc
	config  PollerConfig
	logger  zerolog.Logger
	ctx     context.Context
	cancel  context.CancelFunc

	mu              sync.Mutex
	active          bool
	needsFresh      bool
	closed          bool
	pausedAfterIdle bool
	lastRequest     time.Time
	firstFlight     chan struct{}
	wake            chan struct{}
	waitGroup       sync.WaitGroup
	closeOnce       sync.Once
}

func NewPoller(parent context.Context, store *Store, capture CaptureFunc, config PollerConfig, logger zerolog.Logger) *Poller {
	ctx, cancel := context.WithCancel(parent)
	return &Poller{
		store:   store,
		capture: capture,
		config:  config,
		logger:  logger,
		ctx:     ctx,
		cancel:  cancel,
		wake:    make(chan struct{}, 1),
	}
}

func (p *Poller) Request(ctx context.Context) (Snapshot, error) {
	snapshot, err := p.request(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	return cloneSnapshot(snapshot), nil
}

func (p *Poller) request(ctx context.Context) (Snapshot, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return Snapshot{}, ERR_POLLER_CLOSED
	}
	now := time.Now()
	resumedAfterIdle := false
	if p.active && p.config.DemandDriven && !p.needsFresh && p.config.IdleTimeout > 0 &&
		now.Sub(p.lastRequest) >= p.config.IdleTimeout {
		resumedAfterIdle = true
		p.needsFresh = true
		p.firstFlight = make(chan struct{})
		select {
		case p.wake <- struct{}{}:
		default:
		}
	}
	p.lastRequest = now
	if !p.active {
		resumedAfterIdle = resumedAfterIdle || p.pausedAfterIdle
		p.pausedAfterIdle = false
		p.active = true
		p.needsFresh = true
		p.firstFlight = make(chan struct{})
		p.waitGroup.Add(1)
		go p.run()
	}
	if p.needsFresh {
		flight := p.firstFlight
		p.mu.Unlock()
		if resumedAfterIdle {
			p.logger.Info().Msg("Bbox polling resumed after idle timeout; starting a fresh capture")
		}
		select {
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		case <-p.ctx.Done():
			return Snapshot{}, ERR_POLLER_CLOSED
		case <-flight:
			return p.store.currentSnapshot(), nil
		}
	}
	p.mu.Unlock()
	return p.store.currentSnapshot(), nil
}

func (p *Poller) run() {
	defer p.waitGroup.Done()
	for {
		captureCtx, cancel := context.WithTimeout(p.ctx, p.config.CaptureTimeout)
		snapshot := p.capture(captureCtx)
		cancel()
		p.store.Publish(snapshot)
		if p.config.OnCapture != nil {
			p.config.OnCapture(p.store.Current())
		}

		p.mu.Lock()
		p.needsFresh = false
		if p.firstFlight != nil {
			close(p.firstFlight)
			p.firstFlight = nil
		}
		p.mu.Unlock()

		p.logger.Debug().Bool("up", snapshot.Up).Float64("duration_seconds", snapshot.DurationSeconds).Msg("Bbox capture published")
		if !p.waitForNextCapture() {
			return
		}
	}
}

func (p *Poller) waitForNextCapture() bool {
	nextCapture := time.Now().Add(p.config.Interval)
	for {
		if err := p.ctx.Err(); err != nil {
			p.finish()
			return false
		}
		now := time.Now()
		p.mu.Lock()
		if !p.active || p.closed {
			p.mu.Unlock()
			return false
		}
		pollWait := time.Until(nextCapture)
		if pollWait < 0 {
			pollWait = 0
		}
		wait := pollWait
		if p.config.DemandDriven && p.config.IdleTimeout > 0 {
			idleWait := p.config.IdleTimeout - now.Sub(p.lastRequest)
			if idleWait <= 0 {
				p.active = false
				p.pausedAfterIdle = true
				p.mu.Unlock()
				p.logger.Debug().Msg("Bbox polling paused after idle timeout")
				return false
			}
			if idleWait < wait {
				wait = idleWait
			}
		}
		p.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-p.ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			p.finish()
			return false
		case <-p.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			p.mu.Lock()
			resume := p.needsFresh && p.active && !p.closed
			p.mu.Unlock()
			if resume {
				return true
			}
		case <-timer.C:
		}

		if time.Until(nextCapture) <= 0 {
			return true
		}
	}
}

func (p *Poller) finish() {
	p.mu.Lock()
	p.active = false
	if p.firstFlight != nil {
		close(p.firstFlight)
		p.firstFlight = nil
	}
	p.mu.Unlock()
}

func (p *Poller) Close() {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.cancel()
		p.waitGroup.Wait()
	})
}
