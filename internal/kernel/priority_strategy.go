package kernel

import (
	"cmp"
	"slices"
	"time"

	"github.com/fm39hz/gobroom/internal/extensions"
)

// PriorityFallback tries lower priorities first, preserving configured order
// among members with equal priority.
type PriorityFallback struct {
	OrderedFallback
}

func (PriorityFallback) Plan(_ string, members []MemberRef, _ *StrategyState) []MemberRef {
	planned := slices.Clone(members)
	slices.SortStableFunc(planned, func(left, right MemberRef) int {
		return cmp.Compare(left.Priority, right.Priority)
	})
	return planned
}

// priorityPlan ranks peers within each already ordered tier. Nested models
// retain their positions and own their routing policy.
func (k *Kernel) priorityPlan(snapshot Snapshot, node ModelNode, req NormalizedRequest, members []MemberRef) []MemberRef {
	if node.Strategy != StrategyPriorityFallback || len(members) < 2 {
		return members
	}
	planned := slices.Clone(members)
	now := time.Now()
	class := requestClass(req)
	operation := extensions.Ref{Kind: "operation", ID: string(req.Operation), ContractVersion: req.OperationContractVersion}
	for start := 0; start < len(planned); {
		end := start + 1
		for end < len(planned) && planned[end].Priority == planned[start].Priority {
			end++
		}
		tier := planned[start:end]
		start = end
		if len(tier) < 2 {
			continue
		}
		var candidates []Route
		var positions []int
		var peers []MemberRef
		owners := make(map[string][]int)
		for index, member := range tier {
			if member.Kind == MemberModel || (node.Kind == ModelPhysical && !PhysicalSourceAllowed(node, member)) {
				continue
			}
			positions = append(positions, index)
			peers = append(peers, member)
			for _, route := range resolveRouteMember(snapshot, member) {
				if len(owners[route.ID]) == 0 {
					route.SessionOperationRef = operation
					candidates = append(candidates, route)
				}
				owners[route.ID] = append(owners[route.ID], len(peers)-1)
			}
		}
		if len(peers) < 2 {
			continue
		}
		ranked := k.Scheduler.RankRoutesForSession(candidates, now, class, req.Session.ID)
		// Use the best usable route for each group. Keep unranked members
		// in configured order for the normal execution-time gate recheck.
		seen := make([]bool, len(peers))
		next := 0
		place := func(index int) {
			if !seen[index] {
				tier[positions[next]] = peers[index]
				seen[index] = true
				next++
			}
		}
		if preferred := req.Transport.PreferredConnectionID; preferred != "" {
			for _, route := range ranked {
				if route.CredentialID == preferred {
					for _, index := range owners[route.ID] {
						place(index)
					}
					break
				}
			}
		}
		for _, route := range ranked {
			for _, index := range owners[route.ID] {
				place(index)
			}
		}
		for index := range peers {
			place(index)
		}
	}
	return planned
}
