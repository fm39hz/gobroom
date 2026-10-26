package provider

import (
	"encoding/json"
	"errors"

	"github.com/fm39hz/gobroom/internal/extensions"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

var httpProxyOptionsSchemaRef = extensions.Ref{
	Kind: extensions.SchemaKind, ID: "gobroom.network.http-proxy.options", ContractVersion: 1,
}

const httpProxyOptionsSchemaShape = `{
"type":"object",
"properties":{
  "mode":{"enum":["inherit","direct","proxy"]},
  "proxyUrl":{"type":"string","maxLength":8192},
  "noProxy":{"type":"string","maxLength":32768}
},
"additionalProperties":false
}`

func registerNetworkTransports(runtime *RuntimeRegistry) error {
	if runtime == nil {
		return errors.New("network transport registry is unavailable")
	}
	if err := runtime.RegisterSchemaDocument(httpProxyOptionsSchemaRef, json.RawMessage(httpProxyOptionsSchemaShape)); err != nil {
		return err
	}
	return runtime.RegisterExtension(extensions.Descriptor{
		Ref:                   netpolicy.HTTPProxyTransportRef,
		ImplementationVersion: "1",
		DisplayName:           "HTTP proxy",
		Description:           "Routes a connection through an HTTP proxy, directly, or by inheriting the host route.",
		OptionsSchemaRef:      &httpProxyOptionsSchemaRef,
		ResourceBounds: extensions.ResourceBounds{
			MaxInputBytes: 1 << 16,
		},
	}, func(raw json.RawMessage) (any, error) {
		var policy netpolicy.Policy
		if err := json.Unmarshal(raw, &policy); err != nil {
			return nil, errors.New("HTTP proxy options are invalid")
		}
		if err := policy.Validate(); err != nil {
			return nil, errors.New("HTTP proxy policy is invalid")
		}
		plan, err := netpolicy.ProxyPlan(policy)
		if err != nil {
			return nil, errors.New("HTTP proxy policy cannot be compiled")
		}
		return plan, nil
	})
}
