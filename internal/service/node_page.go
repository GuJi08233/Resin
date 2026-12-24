package service

import (
	"bytes"
	"cmp"
	"container/heap"
	"math"
	"net/netip"
	"strings"
	"time"

	"github.com/Resinat/Resin/internal/node"
)

// NodePage counts all matches, including those outside the requested page.
type NodePage struct {
	Items                  []NodeSummary
	Total                  int
	UniqueEgressIPs        int
	UniqueHealthyEgressIPs int
}

// Snapshot the selected sort field once. Probes may update it during sorting.
type nodeSortKey struct {
	entry   *node.NodeEntry
	text    string
	value   float64
	missing bool
}

func (s *ControlPlaneService) nodeSortKey(entry *node.NodeEntry, by string) nodeSortKey {
	k := nodeSortKey{entry: entry}
	switch by {
	case "created_at":
		k.text = entry.CreatedAt.UTC().Format(time.RFC3339Nano)
	case "failure_count":
		k.value = float64(entry.FailureCount.Load())
	case "region":
		if entry.GetEgressIP().IsValid() {
			if s.GeoIP != nil {
				k.text = entry.GetRegion(s.GeoIP.Lookup)
			} else {
				k.text = entry.GetRegion(nil)
			}
		}
	case "fraud_score":
		if info := entry.GetEgressIPInfo(); info != nil {
			k.value = float64(info.FraudScore)
		} else {
			k.missing = true
		}
	case "latency":
		value, ok := s.referenceLatencyMs(entry)
		k.value, k.missing = value, !ok
	default:
		k.text = s.nodeTagSortKey(entry)
	}
	return k
}

func (s *ControlPlaneService) nodeTagSortKey(entry *node.NodeEntry) string {
	if tag := s.Pool.ResolveNodeDisplayTag(entry.Hash); tag != "" {
		return tag
	}
	bestCreated := int64(math.MaxInt64)
	bestTag := ""
	for _, t := range s.nodeTags(entry) {
		if t.SubscriptionCreatedAtNs < bestCreated {
			bestCreated = t.SubscriptionCreatedAtNs
			bestTag = t.Tag
			continue
		}
		if t.SubscriptionCreatedAtNs == bestCreated && (bestTag == "" || t.Tag < bestTag) {
			bestTag = t.Tag
		}
	}
	return bestTag
}

// Keep the worst retained row at the root, so shallow pages require only
// offset+limit sort keys. Missing measurements stay last in both directions.
type nodeWindow struct {
	keys []nodeSortKey
	desc bool
}

func (w *nodeWindow) compare(a, b nodeSortKey) int {
	if a.missing != b.missing {
		if a.missing {
			return 1
		}
		return -1
	}
	if w.desc {
		a, b = b, a
	}
	if c := strings.Compare(a.text, b.text); c != 0 {
		return c
	}
	if c := cmp.Compare(a.value, b.value); c != 0 {
		return c
	}
	return bytes.Compare(a.entry.Hash[:], b.entry.Hash[:])
}

func (w *nodeWindow) Len() int           { return len(w.keys) }
func (w *nodeWindow) Less(i, j int) bool { return w.compare(w.keys[i], w.keys[j]) > 0 }
func (w *nodeWindow) Swap(i, j int)      { w.keys[i], w.keys[j] = w.keys[j], w.keys[i] }
func (w *nodeWindow) Push(v any)         { w.keys = append(w.keys, v.(nodeSortKey)) }
func (w *nodeWindow) Pop() any {
	last := len(w.keys) - 1
	row := w.keys[last]
	w.keys = w.keys[:last]
	return row
}

// ListNodesPage selects a window before constructing the full summaries.
func (s *ControlPlaneService) ListNodesPage(filters NodeFilters, by string, desc bool, offset, limit int) (NodePage, error) {
	if offset < 0 || limit <= 0 {
		return NodePage{}, invalidArg("invalid node pagination")
	}
	// Non-negative ints can be added in uint even at the largest allowed offset.
	keep := uint(offset) + uint(limit)
	window := nodeWindow{desc: desc}
	page := NodePage{Items: []NodeSummary{}}
	healthy := s.Pool.MakeHealthyAndEnabledEvaluator()
	exits := make(map[netip.Addr]bool)
	err := s.rangeMatchingNodes(filters, func(entry *node.NodeEntry) {
		page.Total++
		if ip := entry.GetEgressIP(); ip.IsValid() && !exits[ip] {
			exits[ip] = healthy(entry)
			if exits[ip] {
				page.UniqueHealthyEgressIPs++
			}
		}
		key := s.nodeSortKey(entry, by)
		if uint(len(window.keys)) < keep {
			heap.Push(&window, key)
		} else if window.compare(key, window.keys[0]) < 0 {
			window.keys[0] = key
			heap.Fix(&window, 0)
		}
	})
	if err != nil {
		return NodePage{}, err
	}
	page.UniqueEgressIPs = len(exits)
	if offset >= page.Total {
		return page, nil
	}
	// The last rows in the retained window are precisely the requested page.
	page.Items = make([]NodeSummary, len(window.keys)-offset)
	for i := len(page.Items) - 1; i >= 0; i-- {
		key := heap.Pop(&window).(nodeSortKey)
		page.Items[i] = s.nodeEntryToSummary(key.entry.Hash, key.entry)
	}
	return page, nil
}
