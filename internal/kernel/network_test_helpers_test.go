package kernel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/fm39hz/gobroom/internal/netpolicy"
)

func testNetworkPolicyKey(policy netpolicy.Policy) string {
	data, _ := json.Marshal(policy)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func testNetworkPolicyPlan(policy netpolicy.Policy) netpolicy.Plan {
	plan, _ := netpolicy.ProxyPlan(policy)
	return plan
}
