package warppool

import (
	"fmt"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/topology"
	"github.com/sagernet/sing-box/adapter"
)

func BenchmarkPickCandidate(b *testing.B) {
	for _, size := range []int{10_000, 100_000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			mgr := topology.NewSubscriptionManager()
			sub := subscription.NewSubscription("s1", "sample", "", true, false)
			mgr.Register(sub)
			pool := topology.NewGlobalNodePool(topology.PoolConfig{SubLookup: mgr.Lookup, MaxConsecutiveFailures: func() int { return 3 }})
			for i := 1; i <= size; i++ {
				raw := []byte(fmt.Sprintf(`{"type":"socks","server":"s%d.example","server_port":1080}`, i))
				h := node.HashFromRawOptions(raw)
				sub.ManagedNodes().StoreNode(h, subscription.ManagedNode{Tags: []string{"sample"}})
				pool.AddNodeFromSub(h, raw, sub.ID)
				entry, _ := pool.GetEntry(h)
				var ob adapter.Outbound = &memoryOutbound{networks: []string{"tcp", "udp"}}
				entry.Outbound.Store(&ob)
				entry.CircuitOpenSince.Store(0)
			}
			m := NewManager(Options{Pool: pool, Subscriptions: mgr})
			cfg := settings{enabled: true, stack: "dual", limit: 300, count: 1, tries: 3}
			b.ReportAllocs()
			for b.Loop() {
				if _, _, ok := m.pickCandidate(cfg, time.Now()); !ok {
					b.Fatal("no candidate")
				}
			}
		})
	}
}
