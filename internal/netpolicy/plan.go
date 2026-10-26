package netpolicy

import (
	"net/http"
	"reflect"
)

// Plan is a factory-compiled resource contract. Build returns a new owned pool;
// BorrowBase uses the caller's pool without taking ownership of it.
type Plan struct {
	BorrowBase bool
	Build      func(http.RoundTripper) (ManagedRoundTripper, error)
}

func (p Plan) valid() bool { return p.BorrowBase != (p.Build != nil) }

func CloneHTTPTransport(base http.RoundTripper) (*http.Transport, error) {
	if base == nil {
		base = http.DefaultTransport
	}
	transport, ok := base.(*http.Transport)
	if !ok || transport == nil {
		return nil, ErrUnsupportedTransport
	}
	clone := transport.Clone()
	for _, callback := range clone.TLSNextProto {
		if callback != nil {
			return nil, ErrUnsupportedTransport
		}
	}
	return clone, nil
}

func ProxyPlan(policy Policy) (Plan, error) {
	if err := policy.Validate(); err != nil {
		return Plan{}, err
	}
	if policy.effectiveMode() == ModeInherit {
		return Plan{BorrowBase: true}, nil
	}
	selector, err := policy.proxyFunc()
	if err != nil {
		return Plan{}, err
	}
	return Plan{Build: func(base http.RoundTripper) (ManagedRoundTripper, error) {
		if transport, ok := base.(*http.Transport); ok {
			clone, err := CloneHTTPTransport(transport)
			if err != nil {
				return nil, err
			}
			clone.Proxy = selector
			clone.ProxyConnectHeader = nil
			clone.GetProxyConnectHeader = nil
			return clone, nil
		}
		if factory, ok := base.(ProxyConfigurer); ok {
			return factory.RebindProxy(selector)
		}
		return nil, ErrUnsupportedTransport
	}}, nil
}

func sameTransport(left, right http.RoundTripper) bool {
	return reflect.ValueOf(left).Comparable() && reflect.ValueOf(right).Comparable() && left == right
}
