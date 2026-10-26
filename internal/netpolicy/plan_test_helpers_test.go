package netpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

func testPolicyKey(policy Policy) string {
	data, _ := json.Marshal(policy)
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}

func testPolicyPlan(policy Policy) Plan {
	plan, _ := ProxyPlan(policy)
	return plan
}
