package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
)

func benchmarkNodePool(size int) *service.ControlPlaneService {
	mgr := topology.NewSubscriptionManager()
	sub := subscription.NewSubscription("s1", "sample", "", true, false)
	mgr.Register(sub)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{SubLookup: mgr.Lookup, MaxConsecutiveFailures: func() int { return 3 }})
	for i := 1; i <= size; i++ {
		raw := []byte(fmt.Sprintf(`{"type":"http","server":"s%d.example","server_port":8080}`, i))
		h := node.HashFromRawOptions(raw)
		sub.ManagedNodes().StoreNode(h, subscription.ManagedNode{Tags: []string{fmt.Sprintf("tag-%06d", i)}})
		pool.AddNodeFromSub(h, raw, sub.ID)
		entry, _ := pool.GetEntry(h)
		ob := testutil.NewNoopOutbound()
		entry.Outbound.Store(&ob)
		entry.CircuitOpenSince.Store(0)
		entry.SetEgressIP(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}))
		entry.SetEgressRegion("us")
		entry.LastEgressUpdate.Store(time.Now().UnixNano())
	}
	return &service.ControlPlaneService{Pool: pool, SubMgr: mgr}
}

func BenchmarkHandleListNodes(b *testing.B) {
	for _, size := range []int{10_000, 100_000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			handler := HandleListNodes(benchmarkNodePool(size))
			for _, limit := range []int{1, 200} {
				b.Run(fmt.Sprintf("limit=%d", limit), func(b *testing.B) {
					path := fmt.Sprintf("/api/v1/nodes?sort_by=tag&sort_order=asc&offset=0&limit=%d", limit)
					req := httptest.NewRequest(http.MethodGet, path, nil)
					b.ReportAllocs()
					var rec *httptest.ResponseRecorder
					for b.Loop() {
						rec = httptest.NewRecorder()
						handler.ServeHTTP(rec, req)
						if rec.Code != http.StatusOK {
							b.Fatal(rec.Code)
						}
					}
					var page nodeListPageResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
						b.Fatal(err)
					}
					if page.Total != size || len(page.Items) != limit || page.UniqueHealthyEgressIPs != size {
						b.Fatalf("total=%d items=%d healthy exits=%d", page.Total, len(page.Items), page.UniqueHealthyEgressIPs)
					}
				})
			}
		})
	}
}
