package orchestrator

import "sync"

// eventBus delivers events to the sink in order on its own goroutine, so the
// engine never runs user code while holding its lock and a slow sink never
// blocks scheduling. The buffer is unbounded.
type eventBus struct {
	sink func(Event)

	mu      sync.Mutex
	cond    *sync.Cond
	buf     []Event
	started bool
	closed  bool
	done    chan struct{}
}

func newEventBus(sink func(Event)) *eventBus {
	b := &eventBus{sink: sink, done: make(chan struct{})}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *eventBus) start() {
	if b.sink == nil {
		return
	}
	b.mu.Lock()
	b.started = true
	b.mu.Unlock()
	go b.loop()
}

func (b *eventBus) push(ev Event) {
	if b.sink == nil {
		return
	}
	b.mu.Lock()
	if !b.closed {
		b.buf = append(b.buf, ev)
		b.cond.Signal()
	}
	b.mu.Unlock()
}

func (b *eventBus) loop() {
	defer close(b.done)
	for {
		b.mu.Lock()
		for len(b.buf) == 0 && !b.closed {
			b.cond.Wait()
		}
		batch := b.buf
		b.buf = nil
		closed := b.closed
		b.mu.Unlock()
		for _, ev := range batch {
			b.sink(ev)
		}
		if closed && len(batch) == 0 {
			return
		}
	}
}

// close stops accepting events, delivers what is buffered, and returns once
// the sink has seen the last one.
func (b *eventBus) close() {
	if b.sink == nil {
		return
	}
	b.mu.Lock()
	started := b.started
	b.closed = true
	b.cond.Signal()
	b.mu.Unlock()
	if started {
		<-b.done
	}
}
