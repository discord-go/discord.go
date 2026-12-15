package bot

import (
	"context"
	"errors"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrCollectorClosed indicates that a collector was cancelled before a
	// matching event arrived.
	ErrCollectorClosed = errors.New("bot: interaction collector closed")
)

// InteractionFilter decides whether an interaction should be collected.
type InteractionFilter func(*InteractionContext) bool

// MessageFilter decides whether a message should be collected.
type MessageFilter func(*MessageContext) bool

// ReactionFilter decides whether a reaction should be collected.
type ReactionFilter func(*ReactionContext) bool

// deliveryGate serializes deliveries for one collector while preserving the
// order in which events were published. Each event waits for the previous
// delivery to the same collector to finish before evaluating its filter.
type deliveryGate struct {
	mu   sync.Mutex
	tail chan struct{}
}

func newDeliveryGate() *deliveryGate {
	tail := make(chan struct{})
	close(tail)
	return &deliveryGate{tail: tail}
}

// enqueue reserves the next delivery slot for a collector. wait is closed
// when the previous delivery has finished; the caller must close done when
// its own delivery has finished.
func (g *deliveryGate) enqueue() (wait <-chan struct{}, done chan struct{}) {
	g.mu.Lock()
	wait = g.tail
	done = make(chan struct{})
	g.tail = done
	g.mu.Unlock()
	return wait, done
}

type interactionCollector struct {
	filter   InteractionFilter
	filterMu *sync.Mutex
	result   chan *InteractionContext
	multi    bool
	gate     *deliveryGate
}

type messageCollector struct {
	filter   MessageFilter
	filterMu *sync.Mutex
	result   chan *MessageContext
	gate     *deliveryGate
}

type reactionCollector struct {
	filter   ReactionFilter
	filterMu *sync.Mutex
	result   chan *ReactionContext
	gate     *deliveryGate
}

// AwaitInteraction waits for one interaction matching filter or context
// cancellation. It is useful for button, select, modal, and wizard flows.
func (b *Bot) AwaitInteraction(ctx context.Context, filter InteractionFilter) (*InteractionContext, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(chan *InteractionContext, 1)
	id := b.subscriptions.Add(1)
	b.collectorMu.Lock()
	if b.interactionCollectors == nil {
		b.interactionCollectors = make(map[uint64]interactionCollector)
	}
	b.interactionCollectors[id] = interactionCollector{filter: filter, filterMu: &sync.Mutex{}, result: result, gate: newDeliveryGate()}
	b.collectorMu.Unlock()
	defer func() {
		b.collectorMu.Lock()
		delete(b.interactionCollectors, id)
		b.collectorMu.Unlock()
	}()
	select {
	case interaction := <-result:
		return interaction, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// AwaitMessage waits for one message matching filter or context cancellation.
func (b *Bot) AwaitMessage(ctx context.Context, filter MessageFilter) (*MessageContext, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(chan *MessageContext, 1)
	id := b.subscriptions.Add(1)
	b.collectorMu.Lock()
	if b.messageCollectors == nil {
		b.messageCollectors = make(map[uint64]messageCollector)
	}
	b.messageCollectors[id] = messageCollector{filter: filter, filterMu: &sync.Mutex{}, result: result, gate: newDeliveryGate()}
	b.collectorMu.Unlock()
	defer func() {
		b.collectorMu.Lock()
		delete(b.messageCollectors, id)
		b.collectorMu.Unlock()
	}()
	select {
	case message := <-result:
		return message, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// publishInteraction delivers the interaction to matching collectors off the
// gateway read loop. Filter functions are user code and may block or panic, so
// they must not run on the read loop.
func (b *Bot) publishInteraction(interaction *InteractionContext) {
	type task struct {
		id        uint64
		collector interactionCollector
		wait      <-chan struct{}
		done      chan struct{}
	}
	b.collectorMu.Lock()
	tasks := make([]task, 0, len(b.interactionCollectors))
	for id, collector := range b.interactionCollectors {
		wait, done := collector.gate.enqueue()
		tasks = append(tasks, task{id: id, collector: collector, wait: wait, done: done})
	}
	b.collectorMu.Unlock()

	for _, item := range tasks {
		item := item
		go func() {
			defer close(item.done)
			<-item.wait
			b.deliverInteraction(item.id, item.collector, interaction)
		}()
	}
}

func (b *Bot) deliverInteraction(id uint64, collector interactionCollector, interaction *InteractionContext) {
	if collector.filterMu != nil {
		collector.filterMu.Lock()
	}
	b.collectorMu.Lock()
	_, active := b.interactionCollectors[id]
	b.collectorMu.Unlock()
	if !active {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		return
	}
	if !b.matchInteractionFilter(collector, interaction) {
		return
	}
	b.collectorMu.Lock()
	current, ok := b.interactionCollectors[id]
	if !ok {
		b.collectorMu.Unlock()
		return
	}
	select {
	case current.result <- interaction:
		if !current.multi {
			delete(b.interactionCollectors, id)
		}
	default:
	}
	b.collectorMu.Unlock()
}

// matchInteractionFilter evaluates a collector filter while filterMu is held
// and releases filterMu before returning. A panicking filter is reported and
// treated as a non-match.
func (b *Bot) matchInteractionFilter(collector interactionCollector, interaction *InteractionContext) (matched bool) {
	defer func() {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		if value := recover(); value != nil {
			b.handlerPanics.Add(1)
			b.reportError(&HandlerPanicError{
				Event: "INTERACTION_CREATE collector filter",
				Value: value,
				Stack: debug.Stack(),
			})
			matched = false
		}
	}()
	if collector.filter == nil {
		return true
	}
	return collector.filter(interaction)
}

// publishMessage delivers the message to matching collectors off the gateway
// read loop.
func (b *Bot) publishMessage(message *MessageContext) {
	type task struct {
		id        uint64
		collector messageCollector
		wait      <-chan struct{}
		done      chan struct{}
	}
	b.collectorMu.Lock()
	tasks := make([]task, 0, len(b.messageCollectors))
	for id, collector := range b.messageCollectors {
		wait, done := collector.gate.enqueue()
		tasks = append(tasks, task{id: id, collector: collector, wait: wait, done: done})
	}
	b.collectorMu.Unlock()

	for _, item := range tasks {
		item := item
		go func() {
			defer close(item.done)
			<-item.wait
			b.deliverMessage(item.id, item.collector, message)
		}()
	}
}

func (b *Bot) deliverMessage(id uint64, collector messageCollector, message *MessageContext) {
	if collector.filterMu != nil {
		collector.filterMu.Lock()
	}
	b.collectorMu.Lock()
	_, active := b.messageCollectors[id]
	b.collectorMu.Unlock()
	if !active {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		return
	}
	if !b.matchMessageFilter(collector, message) {
		return
	}
	b.collectorMu.Lock()
	current, ok := b.messageCollectors[id]
	if !ok {
		b.collectorMu.Unlock()
		return
	}
	select {
	case current.result <- message:
		delete(b.messageCollectors, id)
	default:
	}
	b.collectorMu.Unlock()
}

// matchMessageFilter evaluates a message collector filter while filterMu is
// held and releases filterMu before returning. A panicking filter is reported
// and treated as a non-match.
func (b *Bot) matchMessageFilter(collector messageCollector, message *MessageContext) (matched bool) {
	defer func() {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		if value := recover(); value != nil {
			b.handlerPanics.Add(1)
			b.reportError(&HandlerPanicError{
				Event: "MESSAGE_CREATE collector filter",
				Value: value,
				Stack: debug.Stack(),
			})
			matched = false
		}
	}()
	if collector.filter == nil {
		return true
	}
	return collector.filter(message)
}

// AwaitReaction waits for one reaction matching filter or context
// cancellation. It is useful for confirmation prompts, pagination, and
// reaction-based menus.
func (b *Bot) AwaitReaction(ctx context.Context, filter ReactionFilter) (*ReactionContext, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(chan *ReactionContext, 1)
	id := b.subscriptions.Add(1)
	b.collectorMu.Lock()
	if b.reactionCollectors == nil {
		b.reactionCollectors = make(map[uint64]reactionCollector)
	}
	b.reactionCollectors[id] = reactionCollector{filter: filter, filterMu: &sync.Mutex{}, result: result, gate: newDeliveryGate()}
	b.collectorMu.Unlock()
	defer func() {
		b.collectorMu.Lock()
		delete(b.reactionCollectors, id)
		b.collectorMu.Unlock()
	}()
	select {
	case reaction := <-result:
		return reaction, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// publishReaction delivers the reaction to matching collectors off the gateway
// read loop.
func (b *Bot) publishReaction(reaction *ReactionContext) {
	type task struct {
		id        uint64
		collector reactionCollector
		wait      <-chan struct{}
		done      chan struct{}
	}
	b.collectorMu.Lock()
	tasks := make([]task, 0, len(b.reactionCollectors))
	for id, collector := range b.reactionCollectors {
		wait, done := collector.gate.enqueue()
		tasks = append(tasks, task{id: id, collector: collector, wait: wait, done: done})
	}
	b.collectorMu.Unlock()

	for _, item := range tasks {
		item := item
		go func() {
			defer close(item.done)
			<-item.wait
			b.deliverReaction(item.id, item.collector, reaction)
		}()
	}
}

func (b *Bot) deliverReaction(id uint64, collector reactionCollector, reaction *ReactionContext) {
	if collector.filterMu != nil {
		collector.filterMu.Lock()
	}
	b.collectorMu.Lock()
	_, active := b.reactionCollectors[id]
	b.collectorMu.Unlock()
	if !active {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		return
	}
	if !b.matchReactionFilter(collector, reaction) {
		return
	}
	b.collectorMu.Lock()
	current, ok := b.reactionCollectors[id]
	if !ok {
		b.collectorMu.Unlock()
		return
	}
	select {
	case current.result <- reaction:
		delete(b.reactionCollectors, id)
	default:
	}
	b.collectorMu.Unlock()
}

// matchReactionFilter evaluates a reaction collector filter while filterMu is
// held and releases filterMu before returning. A panicking filter is reported
// and treated as a non-match.
func (b *Bot) matchReactionFilter(collector reactionCollector, reaction *ReactionContext) (matched bool) {
	defer func() {
		if collector.filterMu != nil {
			collector.filterMu.Unlock()
		}
		if value := recover(); value != nil {
			b.handlerPanics.Add(1)
			b.reportError(&HandlerPanicError{
				Event: "MESSAGE_REACTION_ADD collector filter",
				Value: value,
				Stack: debug.Stack(),
			})
			matched = false
		}
	}()
	if collector.filter == nil {
		return true
	}
	return collector.filter(reaction)
}

// CollectInteractions collects multiple interactions matching filter into a
// channel until ctx is cancelled or the collector is stopped. It is a
// general-purpose component collector for message-level interactions —
// buttons, select menus, and modals — that runs until the caller stops it.
//
// The returned channel is buffered (1) and is closed when the collector
// stops. The returned stop function cancels the collector and is safe to
// call multiple times.
//
// Unlike AwaitInteraction, which collects exactly one interaction,
// CollectInteractions is designed for flows that need to receive multiple
// interactions over time, such as live polls, reaction roles, or
// multi-step wizards.
func (b *Bot) CollectInteractions(ctx context.Context, filter InteractionFilter) (<-chan *InteractionContext, func()) {
	if ctx == nil {
		ctx = context.Background()
	}
	result := make(chan *InteractionContext, 16)
	collectorCtx, cancel := context.WithCancel(ctx)
	id := b.subscriptions.Add(1)
	b.collectorMu.Lock()
	if b.interactionCollectors == nil {
		b.interactionCollectors = make(map[uint64]interactionCollector)
	}
	b.interactionCollectors[id] = interactionCollector{filter: filter, filterMu: &sync.Mutex{}, result: result, multi: true, gate: newDeliveryGate()}
	b.collectorMu.Unlock()

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			cancel()
			b.collectorMu.Lock()
			delete(b.interactionCollectors, id)
			close(result)
			b.collectorMu.Unlock()
		})
	}

	go func() {
		<-collectorCtx.Done()
		stop()
	}()

	return result, stop
}

// Every starts a lifecycle-managed background job. The returned function
// cancels the job and is safe to call repeatedly.
func (b *Bot) Every(ctx context.Context, interval time.Duration, job func(context.Context)) func() {
	if interval <= 0 || job == nil {
		return func() {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	b.stateMu.RLock()
	runCtx := b.runCtx
	b.stateMu.RUnlock()
	if runCtx == nil {
		runCtx = context.Background()
	}
	// The job stops when the caller's context is cancelled or reaches its
	// deadline, when the bot's run lifecycle ends, or when the returned stop
	// function is called.
	jobCtx, cancel := context.WithCancel(ctx)
	stopRunWatch := context.AfterFunc(runCtx, cancel)
	id := b.subscriptions.Add(1)
	b.jobsMu.Lock()
	if b.jobs == nil {
		b.jobs = make(map[uint64]context.CancelFunc)
	}
	b.jobs[id] = func() {
		cancel()
	}
	b.jobsMu.Unlock()

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		defer stopRunWatch()
		defer func() {
			b.jobsMu.Lock()
			delete(b.jobs, id)
			b.jobsMu.Unlock()
		}()
		for {
			select {
			case <-jobCtx.Done():
				return
			case <-ticker.C:
				func() {
					defer func() {
						if value := recover(); value != nil {
							b.reportError(&HandlerPanicError{Event: "scheduled job", Value: value})
						}
					}()
					job(jobCtx)
				}()
			}
		}
	}()
	var once atomic.Bool
	return func() {
		if once.CompareAndSwap(false, true) {
			b.jobsMu.Lock()
			cancelJob := b.jobs[id]
			delete(b.jobs, id)
			b.jobsMu.Unlock()
			if cancelJob != nil {
				cancelJob()
			}
		}
	}
}

func (b *Bot) cancelJobs() {
	b.jobsMu.Lock()
	jobs := make([]context.CancelFunc, 0, len(b.jobs))
	for id, cancel := range b.jobs {
		jobs = append(jobs, cancel)
		delete(b.jobs, id)
	}
	b.jobsMu.Unlock()
	for _, cancel := range jobs {
		cancel()
	}
}
