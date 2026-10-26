package netpolicy

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"sync"
	"sync/atomic"
)

// Assignment is the host's resolved policy for a known connection. Hosts must
// include inherited connections too: missing and disabled identities fail closed.
type Assignment struct {
	Policy  Policy
	Enabled bool
}

// ManagedRoundTripper is a reusable transport whose idle pools are owned by the
// manager. Closing idle connections must leave active responses undisturbed.
type ManagedRoundTripper interface {
	http.RoundTripper
	CloseIdleConnections()
}

// ProxyConfigurer optionally lets a custom base transport support overrides.
// RebindProxy must not mutate the base. Each successful call must return a new,
// non-nil transport with independent idle-pool ownership, never the base itself
// or a transport shared with another binding. Ownership of a returned transport
// passes to the manager, including cleanup if a non-nil error is also returned.
// A nil selector means direct networking, as with http.Transport.Proxy.
type ProxyConfigurer interface {
	RebindProxy(func(*http.Request) (*url.URL, error)) (ManagedRoundTripper, error)
}

const managerAssignmentLimit = 65536
const bindingTransportLimit = 64

// These errors deliberately contain no identity, configuration, or extension
// error text; a custom transport's error can itself contain proxy credentials.
var (
	// ErrUnavailable means the manager is closed or the requested identity is
	// absent or disabled. It deliberately reveals no connection identity.
	ErrUnavailable = errors.New("network binding unavailable")
	// ErrStale means a retained binding no longer belongs to the current view.
	ErrStale = errors.New("network binding stale")
	// ErrUnsupportedTransport means a caller transport cannot safely apply an
	// override, or its custom configurer failed the ownership contract.
	ErrUnsupportedTransport = errors.New("network transport cannot apply policy")
	errInvalidAssignments   = errors.New("invalid network assignments")
	errTransportBudget      = errors.New("network transport limit reached")
)

var bindingRevisionSequence atomic.Uint64

type managerView struct {
	closed   bool
	bindings map[string]*binding
}

// Manager publishes connection selections without mutating caller clients or
// transports. Its zero value is usable; NewManager initializes an empty view.
type Manager struct {
	mu   sync.Mutex
	view atomic.Pointer[managerView]
}

func NewManager() *Manager {
	m := &Manager{}
	m.view.Store(&managerView{bindings: make(map[string]*binding)})
	return m
}

// Replace validates and copies the whole assignment set before publication.
// It does not dial. Unchanged assignments retain their bindings and idle pools.
func (m *Manager) Replace(assignments map[string]Assignment) error {
	if m == nil {
		return ErrUnavailable
	}
	if current := m.view.Load(); current != nil && current.closed {
		return ErrUnavailable
	}
	if len(assignments) > managerAssignmentLimit {
		return errInvalidAssignments
	}
	copied := make(map[string]Assignment, len(assignments))
	for id, assignment := range assignments {
		if id == "" {
			return errInvalidAssignments
		}
		if err := assignment.Policy.Validate(); err != nil {
			return errInvalidAssignments
		}
		copied[id] = assignment
	}

	m.mu.Lock()
	previous := m.view.Load()
	if previous != nil && previous.closed {
		m.mu.Unlock()
		return ErrUnavailable
	}
	next := &managerView{bindings: make(map[string]*binding, len(copied))}
	for id, assignment := range copied {
		if previous != nil {
			if old := previous.bindings[id]; old != nil && old.assignment == assignment {
				next.bindings[id] = old
				continue
			}
		}
		// Compile only on the configuration path, before publishing any change.
		// Disabled assignments retain validated config without allocating pools.
		var selector func(*http.Request) (*url.URL, error)
		if assignment.Enabled && assignment.Policy.effectiveMode() != ModeInherit {
			var err error
			selector, err = assignment.Policy.proxyFunc()
			if err != nil {
				m.mu.Unlock()
				return errInvalidAssignments
			}
		}
		next.bindings[id] = &binding{
			manager:    m,
			id:         id,
			assignment: assignment,
			selector:   selector,
			revision:   strconv.FormatUint(bindingRevisionSequence.Add(1), 16),
		}
	}
	m.view.Store(next)
	m.mu.Unlock()

	// Publication revokes old clients immediately. Cleanup is outside the writer
	// lock and affects only idle pools, so active reads keep their caller context.
	if previous != nil {
		for id, old := range previous.bindings {
			if next.bindings[id] != old {
				old.retire()
			}
		}
	}
	return nil
}

func (m *Manager) Context(ctx context.Context, connectionID string) (context.Context, error) {
	if ctx == nil {
		return nil, ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, ErrUnavailable
	}
	view := m.view.Load()
	if view == nil || view.closed {
		return nil, ErrUnavailable
	}
	selected := view.bindings[connectionID]
	if selected == nil || !selected.assignment.Enabled {
		return nil, ErrUnavailable
	}
	return context.WithValue(ctx, bindingContextKey{}, selected), nil
}

// Close revokes all bindings and closes only manager-owned idle pools.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	previous := m.view.Load()
	if previous != nil && previous.closed {
		m.mu.Unlock()
		return
	}
	m.view.Store(&managerView{closed: true})
	m.mu.Unlock()
	if previous != nil {
		for _, old := range previous.bindings {
			old.retire()
		}
	}
}

type binding struct {
	manager    *Manager
	id         string
	assignment Assignment
	selector   func(*http.Request) (*url.URL, error)
	revision   string
	mu         sync.Mutex
	retired    bool
	cache      map[http.RoundTripper]*bindingRoundTripper
}

func (b *binding) current() error {
	if b == nil || b.manager == nil || !b.assignment.Enabled {
		return ErrUnavailable
	}
	view := b.manager.view.Load()
	if view == nil || view.closed {
		return ErrUnavailable
	}
	if view.bindings[b.id] != b {
		return ErrStale
	}
	return nil
}

func (b *binding) validate(ctx context.Context) error {
	if ctx == nil {
		return ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.current()
}

func (b *binding) client(base *http.Client) (*http.Client, error) {
	if err := b.current(); err != nil {
		return nil, err
	}
	if base == nil {
		base = http.DefaultClient
	}
	snapshot := *base
	transport := snapshot.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if nilRoundTripper(transport) {
		return nil, ErrUnsupportedTransport
	}
	if selected, ok := transport.(*bindingRoundTripper); ok {
		// Consumers may resolve a client more than once (for example, OAuth
		// followed by its HTTP driver). Retain the guard and pool, while still
		// snapshotting client fields. Another binding's guard is never unwrapped.
		if selected.binding != b {
			return nil, ErrUnsupportedTransport
		}
		return &snapshot, nil
	}
	if b.assignment.Policy.effectiveMode() == ModeInherit {
		// Inheritance owns no pool and accepts even non-comparable transports.
		snapshot.Transport = &bindingRoundTripper{binding: b, transport: transport}
		return &snapshot, nil
	}
	// Value.Comparable also rejects a struct with an interface field containing
	// a slice/map; checking the static type alone would still permit a map panic.
	if !reflect.ValueOf(transport).Comparable() || transport != transport {
		return nil, ErrUnsupportedTransport
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.current(); err != nil {
		return nil, err
	}
	if b.retired {
		return nil, ErrStale
	}
	if cached := b.cache[transport]; cached != nil {
		snapshot.Transport = cached
		return &snapshot, nil
	}
	if len(b.cache) >= bindingTransportLimit {
		return nil, errTransportBudget
	}
	var owned ManagedRoundTripper
	switch baseTransport := transport.(type) {
	case *http.Transport:
		clone := baseTransport.Clone()
		// Clone omits automatically installed stdlib HTTP/2 callbacks, but
		// preserves caller callbacks and their captured (possibly shared) pools.
		// Only an explicit rebinding factory can claim ownership of those pools.
		for _, callback := range clone.TLSNextProto {
			if callback != nil {
				return nil, ErrUnsupportedTransport
			}
		}
		clone.Proxy = b.selector
		// CONNECT metadata belongs to the old proxy, not the origin protocol.
		// Selected proxy URL credentials are applied by net/http itself.
		clone.ProxyConnectHeader = nil
		clone.GetProxyConnectHeader = nil
		owned = clone
	case ProxyConfigurer:
		result, err := baseTransport.RebindProxy(b.selector)
		if nilRoundTripper(result) {
			return nil, ErrUnsupportedTransport
		}
		// Never take ownership of the base, even if the extension violates its
		// contract. Base keys are already known comparable at this point.
		if reflect.ValueOf(result).Comparable() && http.RoundTripper(result) == transport {
			return nil, ErrUnsupportedTransport
		}
		if err != nil {
			result.CloseIdleConnections()
			return nil, ErrUnsupportedTransport
		}
		owned = result
	default:
		return nil, ErrUnsupportedTransport
	}
	wrapped := &bindingRoundTripper{binding: b, transport: owned, owned: owned}
	if b.cache == nil {
		b.cache = make(map[http.RoundTripper]*bindingRoundTripper)
	}
	b.cache[transport] = wrapped
	snapshot.Transport = wrapped
	return &snapshot, nil
}

func nilRoundTripper(transport http.RoundTripper) bool {
	if transport == nil {
		return true
	}
	value := reflect.ValueOf(transport)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func (b *binding) retire() {
	b.mu.Lock()
	if b.retired {
		b.mu.Unlock()
		return
	}
	b.retired = true
	cache := b.cache
	b.cache = nil
	b.mu.Unlock()
	for _, transport := range cache {
		transport.owned.CloseIdleConnections()
	}
}

type bindingRoundTripper struct {
	binding   *binding
	transport http.RoundTripper
	owned     ManagedRoundTripper
}

func (r *bindingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil {
		return nil, ErrUnavailable
	}
	// Dispatch linearizes at this guard. A request admitted before replacement
	// may finish; no manager/cache lock spans network I/O or response reads.
	if err := r.binding.validate(req.Context()); err != nil {
		// The guard is the RoundTripper for rejected requests and must fulfill
		// its body ownership contract. Admitted bodies belong to the delegate.
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	return r.transport.RoundTrip(req)
}
