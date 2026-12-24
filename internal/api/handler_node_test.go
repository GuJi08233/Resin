package api

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ipinfo"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/probe"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
)

func addNodeForNodeListTest(t *testing.T, cp *service.ControlPlaneService, sub *subscription.Subscription, raw string, egressIP string) {
	addNodeForNodeListTestWithTag(t, cp, sub, raw, egressIP, "tag")
}

func addNodeForNodeListTestWithTag(
	t *testing.T,
	cp *service.ControlPlaneService,
	sub *subscription.Subscription,
	raw string,
	egressIP string,
	tag string,
) {
	t.Helper()

	hash := node.HashFromRawOptions([]byte(raw))
	cp.Pool.AddNodeFromSub(hash, []byte(raw), sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{tag}})

	if egressIP == "" {
		return
	}
	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	entry.SetEgressIP(netip.MustParseAddr(egressIP))
}

func markNodeHealthyForNodeListTest(t *testing.T, cp *service.ControlPlaneService, raw string) {
	t.Helper()

	hash := node.HashFromRawOptions([]byte(raw))
	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	ob := testutil.NewNoopOutbound()
	entry.Outbound.Store(&ob)
	entry.CircuitOpenSince.Store(0)
}

func TestHandleListNodes_TagKeywordFiltersByNodeName(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	subA := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(subA)

	addNodeForNodeListTestWithTag(t, cp, subA, `{"type":"ss","server":"1.1.1.1","port":443}`, "", "hongkong-fast-01")
	addNodeForNodeListTestWithTag(t, cp, subA, `{"type":"ss","server":"2.2.2.2","port":443}`, "", "japan-slow-01")

	rec := doJSONRequest(
		t,
		srv,
		http.MethodGet,
		"/api/v1/nodes?subscription_id="+subA.ID+"&tag_keyword=FAST",
		nil,
		true,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes with tag_keyword status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["total"] != float64(1) {
		t.Fatalf("tag_keyword total: got %v, want 1", body["total"])
	}
}

func TestHandleListNodes_UniqueEgressIPsUsesFilteredResult(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	subA := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	subB := subscription.NewSubscription("22222222-2222-2222-2222-222222222222", "sub-b", "https://example.com/b", true, false)
	cp.SubMgr.Register(subA)
	cp.SubMgr.Register(subB)

	const rawA1 = `{"type":"ss","server":"1.1.1.1","port":443}`
	const rawA2 = `{"type":"ss","server":"2.2.2.2","port":443}`
	const rawA3 = `{"type":"ss","server":"3.3.3.3","port":443}`
	const rawA4 = `{"type":"ss","server":"4.4.4.4","port":443}`
	const rawB1 = `{"type":"ss","server":"5.5.5.5","port":443}`

	addNodeForNodeListTest(t, cp, subA, rawA1, "203.0.113.10")
	addNodeForNodeListTest(t, cp, subA, rawA2, "203.0.113.10")
	addNodeForNodeListTest(t, cp, subA, rawA3, "203.0.113.11")
	addNodeForNodeListTest(t, cp, subA, rawA4, "")
	addNodeForNodeListTest(t, cp, subB, rawB1, "203.0.113.99")

	// Healthy condition: has outbound + not circuit-open.
	markNodeHealthyForNodeListTest(t, cp, rawA1)
	markNodeHealthyForNodeListTest(t, cp, rawA2)

	rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?subscription_id="+subA.ID, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["total"] != float64(4) {
		t.Fatalf("total: got %v, want 4", body["total"])
	}
	if body["unique_egress_ips"] != float64(2) {
		t.Fatalf("unique_egress_ips: got %v, want 2", body["unique_egress_ips"])
	}
	if body["unique_healthy_egress_ips"] != float64(1) {
		t.Fatalf("unique_healthy_egress_ips: got %v, want 1", body["unique_healthy_egress_ips"])
	}

	rec = doJSONRequest(
		t,
		srv,
		http.MethodGet,
		"/api/v1/nodes?subscription_id="+subA.ID+"&limit=1",
		nil,
		true,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes paged status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body = decodeJSONMap(t, rec)
	if body["total"] != float64(4) {
		t.Fatalf("paged total: got %v, want 4", body["total"])
	}
	if body["unique_egress_ips"] != float64(2) {
		t.Fatalf("paged unique_egress_ips: got %v, want 2", body["unique_egress_ips"])
	}
	if body["unique_healthy_egress_ips"] != float64(1) {
		t.Fatalf("paged unique_healthy_egress_ips: got %v, want 1", body["unique_healthy_egress_ips"])
	}

	rec = doJSONRequest(
		t,
		srv,
		http.MethodGet,
		"/api/v1/nodes?subscription_id="+subA.ID+"&egress_ip=203.0.113.10",
		nil,
		true,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes with egress filter status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body = decodeJSONMap(t, rec)
	if body["total"] != float64(2) {
		t.Fatalf("filtered total: got %v, want 2", body["total"])
	}
	if body["unique_egress_ips"] != float64(1) {
		t.Fatalf("filtered unique_egress_ips: got %v, want 1", body["unique_egress_ips"])
	}
	if body["unique_healthy_egress_ips"] != float64(1) {
		t.Fatalf("filtered unique_healthy_egress_ips: got %v, want 1", body["unique_healthy_egress_ips"])
	}
}

func TestHandleListNodes_IncludesReferenceLatencyMs(t *testing.T) {
	srv, cp, runtimeCfg := newControlPlaneTestServer(t)

	cfg := config.NewDefaultRuntimeConfig()
	cfg.LatencyAuthorities = []string{"cloudflare.com", "github.com", "google.com"}
	runtimeCfg.Store(cfg)

	subA := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(subA)

	raw := `{"type":"ss","server":"1.1.1.1","port":443}`
	hash := node.HashFromRawOptions([]byte(raw))
	addNodeForNodeListTest(t, cp, subA, raw, "203.0.113.10")

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	entry.LatencyTable.LoadEntry("cloudflare.com", node.DomainLatencyStats{
		Ewma:        40 * time.Millisecond,
		LastUpdated: time.Now(),
	})
	entry.LatencyTable.LoadEntry("github.com", node.DomainLatencyStats{
		Ewma:        80 * time.Millisecond,
		LastUpdated: time.Now(),
	})
	entry.LatencyTable.LoadEntry("example.com", node.DomainLatencyStats{
		Ewma:        10 * time.Millisecond,
		LastUpdated: time.Now(),
	})

	rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?subscription_id="+subA.ID, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	body := decodeJSONMap(t, rec)
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items mismatch: got %T len=%d", body["items"], len(items))
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("item type: got %T", items[0])
	}
	if item["reference_latency_ms"] != float64(60) {
		t.Fatalf("reference_latency_ms: got %v, want 60", item["reference_latency_ms"])
	}
}

func TestHandleProbeEgress_ReturnsRegion(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	raw := []byte(`{"type":"ss","server":"1.1.1.1","port":443}`)
	hash := node.HashFromRawOptions(raw)
	cp.Pool.AddNodeFromSub(hash, raw, sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"tag"}})

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	ob := testutil.NewNoopOutbound()
	entry.Outbound.Store(&ob)

	cp.ProbeMgr = probe.NewProbeManager(probe.ProbeConfig{
		Pool: cp.Pool,
		Fetcher: func(_ node.Hash, _ string) ([]byte, time.Duration, error) {
			return []byte("ip=203.0.113.88\nloc=JP"), 25 * time.Millisecond, nil
		},
	})

	rec := doJSONRequest(t, srv, http.MethodPost, "/api/v1/nodes/"+hash.Hex()+"/actions/probe-egress", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe-egress status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["egress_ip"] != "203.0.113.88" {
		t.Fatalf("egress_ip: got %v, want %q", body["egress_ip"], "203.0.113.88")
	}
	if body["region"] != "jp" {
		t.Fatalf("region: got %v, want %q", body["region"], "jp")
	}
}

func TestHandleListNodes_EnabledFilter(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	subEnabled := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-enabled", "https://example.com/a", true, false)
	subDisabled := subscription.NewSubscription("22222222-2222-2222-2222-222222222222", "sub-disabled", "https://example.com/b", false, false)
	cp.SubMgr.Register(subEnabled)
	cp.SubMgr.Register(subDisabled)

	addNodeForNodeListTestWithTag(t, cp, subEnabled, `{"type":"ss","server":"1.1.1.1","port":443}`, "", "enabled-tag")
	addNodeForNodeListTestWithTag(t, cp, subDisabled, `{"type":"ss","server":"2.2.2.2","port":443}`, "", "disabled-tag")

	rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?enabled=true", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("enabled=true status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["total"] != float64(1) {
		t.Fatalf("enabled=true total: got %v, want 1", body["total"])
	}

	rec = doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?enabled=false", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("enabled=false status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body = decodeJSONMap(t, rec)
	if body["total"] != float64(1) {
		t.Fatalf("enabled=false total: got %v, want 1", body["total"])
	}
}

func TestHandleProbeIPInfo_ReturnsProfile(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	raw := []byte(`{"type":"ss","server":"1.1.1.1","port":443}`)
	hash := node.HashFromRawOptions(raw)
	cp.Pool.AddNodeFromSub(hash, raw, sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"tag"}})

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	ob := testutil.NewNoopOutbound()
	entry.Outbound.Store(&ob)

	cp.ProbeMgr = probe.NewProbeManager(probe.ProbeConfig{
		Pool: cp.Pool,
		Fetcher: func(_ node.Hash, _ string) ([]byte, time.Duration, error) {
			return []byte(`{"ip":"203.0.113.88","asn":64500,"asOrganization":"Example ISP",` +
				`"countryCode":"JP","fraudScore":56,"isResidential":false,"isBroadcast":true}`), 0, nil
		},
	})

	rec := doJSONRequest(t, srv, http.MethodPost, "/api/v1/nodes/"+hash.Hex()+"/actions/probe-ipinfo", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe-ipinfo status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["ip"] != "203.0.113.88" {
		t.Fatalf("ip: got %v", body["ip"])
	}
	if body["asn"] != float64(64500) {
		t.Fatalf("asn: got %v", body["asn"])
	}
	if body["fraud_score"] != float64(56) {
		t.Fatalf("fraud_score: got %v", body["fraud_score"])
	}
	if body["risk_level"] != "medium_risk" {
		t.Fatalf("risk_level: got %v", body["risk_level"])
	}
	if body["is_broadcast"] != true {
		t.Fatalf("is_broadcast: got %v", body["is_broadcast"])
	}
}

func TestListNodes_IncludesIPInfo(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	raw := []byte(`{"type":"ss","server":"1.1.1.1","port":443}`)
	hash := node.HashFromRawOptions(raw)
	cp.Pool.AddNodeFromSub(hash, raw, sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"tag"}})

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	entry.SetEgressIPInfo(&ipinfo.Info{
		IP:         "203.0.113.88",
		ASN:        64500,
		FraudScore: 10,
		RiskLevel:  ipinfo.RiskLevelVeryClean,
	})
	entry.LastIPInfoProbeAttempt.Store(time.Now().UnixNano())

	rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?subscription_id="+sub.ID, nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("list nodes status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("items mismatch: got %T len=%d", body["items"], len(items))
	}
	item, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("item type: got %T", items[0])
	}
	info, ok := item["ipinfo"].(map[string]any)
	if !ok {
		t.Fatalf("ipinfo missing: got %T", item["ipinfo"])
	}
	if info["ip"] != "203.0.113.88" || info["risk_level"] != "very_clean" {
		t.Fatalf("ipinfo: got %+v", info)
	}
	if item["last_ipinfo_probe_attempt"] == nil || item["last_ipinfo_probe_attempt"] == "" {
		t.Fatalf("last_ipinfo_probe_attempt missing: %v", item["last_ipinfo_probe_attempt"])
	}
}

func addNodeWithIPInfoForTest(
	t *testing.T,
	cp *service.ControlPlaneService,
	sub *subscription.Subscription,
	raw string,
	info *ipinfo.Info,
) node.Hash {
	t.Helper()

	hash := node.HashFromRawOptions([]byte(raw))
	cp.Pool.AddNodeFromSub(hash, []byte(raw), sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"tag"}})

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	entry.SetEgressIPInfo(info)
	return hash
}

func TestHandleListNodes_IPInfoFilters(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"1.1.1.1","port":443}`, &ipinfo.Info{
		IP: "203.0.113.1", ASN: 64500, FraudScore: 5, IsResidential: true,
	})
	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"2.2.2.2","port":443}`, &ipinfo.Info{
		IP: "203.0.113.2", ASN: 64501, FraudScore: 45, IsBroadcast: true,
	})
	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"3.3.3.3","port":443}`, &ipinfo.Info{
		IP: "203.0.113.3", ASN: 64502, FraudScore: 95,
	})
	addNodeForNodeListTest(t, cp, sub, `{"type":"ss","server":"4.4.4.4","port":443}`, "")

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{name: "max score", query: "&max_fraud_score=50", want: 2},
		{name: "min score", query: "&min_fraud_score=45", want: 2},
		{name: "score range", query: "&min_fraud_score=10&max_fraud_score=50", want: 1},
		{name: "residential", query: "&ip_type=residential", want: 1},
		{name: "hosting", query: "&ip_type=hosting", want: 2},
		{name: "broadcast", query: "&native=broadcast", want: 1},
		{name: "native", query: "&native=native", want: 2},
		{name: "asn include", query: "&asn=AS64501", want: 1},
		{name: "asn repeated include", query: "&asn=64500&asn=64502", want: 2},
		{name: "asn comma include", query: "&asn=64500,64502", want: 2},
		{name: "asn exclude", query: "&asn=!64500", want: 2},
		{name: "has ipinfo", query: "&has_ipinfo=true", want: 3},
		{name: "missing ipinfo", query: "&has_ipinfo=false", want: 1},
		{name: "active filter excludes unknown profile", query: "&max_fraud_score=100", want: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONRequest(
				t,
				srv,
				http.MethodGet,
				"/api/v1/nodes?subscription_id="+sub.ID+tc.query,
				nil,
				true,
			)
			if rec.Code != http.StatusOK {
				t.Fatalf("status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
			}
			body := decodeJSONMap(t, rec)
			if body["total"] != float64(tc.want) {
				t.Fatalf("total: got %v, want %d", body["total"], tc.want)
			}
		})
	}
}

func TestHandleListNodes_IPInfoFilterValidation(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	invalidQueries := []string{
		"max_fraud_score=101",
		"max_fraud_score=-1",
		"max_fraud_score=abc",
		"min_fraud_score=60&max_fraud_score=40",
		"ip_type=datacenter",
		"native=unknown",
		"asn=ASabc",
		"asn=0",
		"has_ipinfo=maybe",
		"sort_by=fraud_score_nope",
	}
	for _, query := range invalidQueries {
		t.Run(query, func(t *testing.T) {
			rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?"+query, nil, true)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status: got %d, want %d, body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			assertErrorCode(t, rec, "INVALID_ARGUMENT")
		})
	}
}

func TestHandleListNodes_SortByFraudScore(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"1.1.1.1","port":443}`, &ipinfo.Info{IP: "1.1.1.1", FraudScore: 70})
	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"2.2.2.2","port":443}`, &ipinfo.Info{IP: "2.2.2.2", FraudScore: 10})
	addNodeWithIPInfoForTest(t, cp, sub, `{"type":"ss","server":"3.3.3.3","port":443}`, &ipinfo.Info{IP: "3.3.3.3", FraudScore: 40})
	addNodeForNodeListTest(t, cp, sub, `{"type":"ss","server":"4.4.4.4","port":443}`, "")

	rec := doJSONRequest(
		t,
		srv,
		http.MethodGet,
		"/api/v1/nodes?subscription_id="+sub.ID+"&sort_by=fraud_score&sort_order=asc",
		nil,
		true,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	items, ok := body["items"].([]any)
	if !ok || len(items) != 4 {
		t.Fatalf("items: got %T len=%d", body["items"], len(items))
	}
	scores := make([]float64, 0, len(items))
	for _, item := range items {
		nodeItem := item.(map[string]any)
		info, _ := nodeItem["ipinfo"].(map[string]any)
		if info == nil {
			scores = append(scores, -1)
			continue
		}
		scores = append(scores, info["fraud_score"].(float64))
	}
	want := []float64{10, 40, 70, -1}
	for i := range want {
		if scores[i] != want[i] {
			t.Fatalf("asc scores = %v, want %v", scores, want)
		}
	}

	rec = doJSONRequest(
		t,
		srv,
		http.MethodGet,
		"/api/v1/nodes?subscription_id="+sub.ID+"&sort_by=fraud_score&sort_order=desc",
		nil,
		true,
	)
	if rec.Code != http.StatusOK {
		t.Fatalf("desc status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	body = decodeJSONMap(t, rec)
	items = body["items"].([]any)
	for i, item := range items {
		nodeItem := item.(map[string]any)
		info, _ := nodeItem["ipinfo"].(map[string]any)
		if info == nil {
			if i != len(items)-1 {
				t.Fatalf("node without profile should sort last, got index %d", i)
			}
			continue
		}
	}
}

func addNodeWithRegionAndLatencyForTest(
	t *testing.T,
	cp *service.ControlPlaneService,
	sub *subscription.Subscription,
	raw string,
	region string,
	latMs int,
) node.Hash {
	t.Helper()

	hash := node.HashFromRawOptions([]byte(raw))
	cp.Pool.AddNodeFromSub(hash, []byte(raw), sub.ID)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{Tags: []string{"tag-" + region}})

	entry, ok := cp.Pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing after add", hash.Hex())
	}
	if region != "" {
		entry.SetEgressRegion(region)
	}
	if latMs > 0 {
		entry.LatencyTable.LoadEntry("gstatic.com", node.DomainLatencyStats{
			Ewma:        time.Duration(latMs) * time.Millisecond,
			LastUpdated: time.Now(),
		})
	}
	return hash
}

func TestHandleListNodes_ContinentAndLatencyFilters(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"1.1.1.1","port":443}`, "hk", 50)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"2.2.2.2","port":443}`, "de", 180)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"3.3.3.3","port":443}`, "fr", 420)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"4.4.4.4","port":443}`, "us", 0)

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{name: "continent eu", query: "&continent=eu", want: 2},
		{name: "continent comma list", query: "&continent=as,eu", want: 3},
		{name: "continent repeated", query: "&continent=as&continent=na", want: 2},
		{name: "continent exclude", query: "&continent=!eu", want: 2},
		{name: "continent plus region", query: "&continent=eu&region=de", want: 1},
		{name: "max latency", query: "&max_latency_ms=200", want: 2},
		{name: "min latency", query: "&min_latency_ms=180", want: 2},
		{name: "latency range", query: "&min_latency_ms=100&max_latency_ms=300", want: 1},
		{name: "has latency true", query: "&has_latency=true", want: 3},
		{name: "has latency false", query: "&has_latency=false", want: 1},
		{name: "combined continent and latency", query: "&continent=eu&max_latency_ms=250", want: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSONRequest(
				t,
				srv,
				http.MethodGet,
				"/api/v1/nodes?subscription_id="+sub.ID+tc.query,
				nil,
				true,
			)
			if rec.Code != http.StatusOK {
				t.Fatalf("status: got %d, want %d, body=%s", rec.Code, http.StatusOK, rec.Body.String())
			}
			body := decodeJSONMap(t, rec)
			if body["total"] != float64(tc.want) {
				t.Fatalf("total: got %v, want %d", body["total"], tc.want)
			}
		})
	}
}

func TestHandleListNodes_ContinentAndLatencyFilterValidation(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	invalidQueries := []string{
		"continent=europe",
		"continent=!zz",
		"min_latency_ms=-1",
		"max_latency_ms=-10",
		"max_latency_ms=abc",
		"min_latency_ms=300&max_latency_ms=100",
		"has_latency=maybe",
	}
	for _, query := range invalidQueries {
		t.Run(query, func(t *testing.T) {
			rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes?"+query, nil, true)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status: got %d, want 400, body=%s", rec.Code, rec.Body.String())
			}
			assertErrorCode(t, rec, "INVALID_ARGUMENT")
		})
	}
}

func TestHandleListNodes_SortByLatency(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sub-a", "https://example.com/a", true, false)
	cp.SubMgr.Register(sub)

	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"1.1.1.1","port":443}`, "hk", 350)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"2.2.2.2","port":443}`, "de", 50)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"3.3.3.3","port":443}`, "fr", 180)
	addNodeWithRegionAndLatencyForTest(t, cp, sub, `{"type":"ss","server":"4.4.4.4","port":443}`, "us", 0)

	checkOrder := func(order string, want []float64) {
		t.Helper()
		rec := doJSONRequest(
			t,
			srv,
			http.MethodGet,
			"/api/v1/nodes?subscription_id="+sub.ID+"&sort_by=latency&sort_order="+order,
			nil,
			true,
		)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status: got %d, want 200, body=%s", order, rec.Code, rec.Body.String())
		}
		body := decodeJSONMap(t, rec)
		items := body["items"].([]any)
		if len(items) != len(want) {
			t.Fatalf("%s items len = %d, want %d", order, len(items), len(want))
		}
		got := make([]float64, 0, len(items))
		for _, item := range items {
			nodeItem := item.(map[string]any)
			if v, ok := nodeItem["reference_latency_ms"].(float64); ok {
				got = append(got, v)
			} else {
				got = append(got, -1)
			}
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s latencies = %v, want %v", order, got, want)
			}
		}
	}

	checkOrder("asc", []float64{50, 180, 350, -1})
	checkOrder("desc", []float64{350, 180, 50, -1})
}

func TestHandleExportNode(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)

	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "my-sub", "https://example.com/sub", true, false)
	cp.SubMgr.Register(sub)

	raw := `{"type":"vless","server":"edge.example.com","server_port":443,"uuid":"11111111-2222-3333-4444-555555555555","tls":{"enabled":true,"server_name":"edge.example.com"}}`
	hash := node.HashFromRawOptions([]byte(raw))
	addNodeForNodeListTestWithTag(t, cp, sub, raw, "203.0.113.10", "JP-01")

	rec := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes/"+hash.Hex()+"/export", nil, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("export status = %d, want 200, body=%s", rec.Code, rec.Body.String())
	}
	body := decodeJSONMap(t, rec)
	if body["node_hash"] != hash.Hex() {
		t.Fatalf("node_hash = %v, want %s", body["node_hash"], hash.Hex())
	}
	if body["tag"] != "my-sub/JP-01" {
		t.Fatalf("tag = %v, want %q", body["tag"], "my-sub/JP-01")
	}
	if body["protocol"] != "vless" || body["exportable"] != true {
		t.Fatalf("unexpected metadata: %+v", body)
	}
	if uri, _ := body["uri"].(string); uri == "" {
		t.Fatalf("expected non-empty uri")
	}
	if b64, _ := body["base64"].(string); b64 == "" {
		t.Fatalf("expected non-empty base64")
	}
	if clash, _ := body["clash_yaml"].(string); clash == "" {
		t.Fatalf("expected non-empty clash_yaml")
	}
	if sb, _ := body["singbox_json"].(string); sb == "" {
		t.Fatalf("expected non-empty singbox_json")
	}

	// Managed WARP derived node should return exportable=false with parent_hash.
	warpSub := subscription.NewWarpSubscription(true)
	cp.SubMgr.Register(warpSub)
	markNodeHealthyForNodeListTest(t, cp, raw)

	warpRaw := []byte(`{"type":"resin-warp","parent_hash":"` + hash.Hex() + `","family":"ipv4","slot":1,"generation":1}`)
	warpHash := node.HashFromRawOptions(warpRaw)
	parentEntry, _ := cp.Pool.GetEntry(hash)
	warpEntry := node.NewNodeEntry(warpHash, warpRaw, time.Now(), 8)
	parentCopy := hash
	warpEntry.ParentHash = &parentCopy
	warpEntry.WarpFamily = "ipv4"
	warpOutbound := testutil.NewNoopOutbound()
	warpEntry.Outbound.Store(&warpOutbound)
	if !cp.Pool.AddDerivedNode(warpEntry, parentEntry) {
		t.Fatalf("failed to add derived warp node")
	}

	recWarp := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes/"+warpHash.Hex()+"/export", nil, true)
	if recWarp.Code != http.StatusOK {
		t.Fatalf("warp export status = %d, want 200, body=%s", recWarp.Code, recWarp.Body.String())
	}
	warpBody := decodeJSONMap(t, recWarp)
	if warpBody["exportable"] != false || warpBody["parent_hash"] != hash.Hex() || warpBody["warp_family"] != "ipv4" {
		t.Fatalf("unexpected warp export response: %+v", warpBody)
	}

	// Invalid hash -> 400.
	recBad := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes/not-a-hash/export", nil, true)
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("invalid hash status = %d, want 400", recBad.Code)
	}

	// Missing node -> 404.
	recMissing := doJSONRequest(t, srv, http.MethodGet, "/api/v1/nodes/ffffffffffffffffffffffffffffffff/export", nil, true)
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing node status = %d, want 404", recMissing.Code)
	}
}

func TestHandleListNodes_PageOrderAndCounts(t *testing.T) {
	srv, cp, _ := newControlPlaneTestServer(t)
	sub := subscription.NewSubscription("11111111-1111-1111-1111-111111111111", "sample", "", true, false)
	cp.SubMgr.Register(sub)
	var hashes []string
	for i := 0; i < 7; i++ {
		raw := fmt.Sprintf(`{"type":"http","server":"n%d.example","server_port":80}`, i)
		addNodeForNodeListTestWithTag(t, cp, sub, raw, fmt.Sprintf("192.0.2.%d", i/2+1), "same")
		if i%2 == 0 {
			markNodeHealthyForNodeListTest(t, cp, raw)
		}
		hashes = append(hashes, node.HashFromRawOptions([]byte(raw)).Hex())
	}
	slices.Sort(hashes)
	for _, direction := range []string{"asc", "desc"} {
		if direction == "desc" {
			slices.Reverse(hashes)
		}
		for _, offset := range []int{0, 2, 6, 7, math.MaxInt} {
			path := fmt.Sprintf("/api/v1/nodes?sort_by=tag&sort_order=%s&limit=2&offset=%d", direction, offset)
			rec := doJSONRequest(t, srv, http.MethodGet, path, nil, true)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: %s", path, rec.Body)
			}
			body := decodeJSONMap(t, rec)
			if body["total"] != float64(7) || body["unique_egress_ips"] != float64(4) || body["unique_healthy_egress_ips"] != float64(4) {
				t.Fatalf("%s: bad global counts %+v", path, body)
			}
			items, ok := body["items"].([]any)
			start := min(offset, len(hashes))
			want := hashes[start:min(start+2, len(hashes))]
			if !ok || len(items) != len(want) {
				t.Fatalf("%s: items=%v want %v", path, items, want)
			}
			for i, item := range items {
				if item.(map[string]any)["node_hash"] != want[i] {
					t.Fatalf("%s: got %v want %v", path, items, want)
				}
			}
		}
	}
}
