package subscription

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func decodeMap(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal json: %v\nraw=%s", err, string(raw))
	}
	return m
}

func assertRoundTripParse(t *testing.T, format string, content string, wantType string, wantTag string) map[string]any {
	t.Helper()
	parsed, err := ParseGeneralSubscription([]byte(content))
	if err != nil {
		t.Fatalf("%s round-trip parse failed: %v\ncontent:\n%s", format, err, content)
	}
	if len(parsed) != 1 {
		t.Fatalf("%s round-trip parsed %d nodes, want 1\ncontent:\n%s", format, len(parsed), content)
	}
	if wantTag != "" && parsed[0].Tag != wantTag {
		t.Fatalf("%s round-trip tag = %q, want %q\ncontent:\n%s", format, parsed[0].Tag, wantTag, content)
	}
	m := decodeMap(t, parsed[0].RawOptions)
	if m["type"] != wantType {
		t.Fatalf("%s round-trip type = %v, want %q\ncontent:\n%s", format, m["type"], wantType, content)
	}
	return m
}

func TestExportNode_VLESSRealityAndWS(t *testing.T) {
	t.Run("reality-vision", func(t *testing.T) {
		raw := json.RawMessage(`{
			"type": "vless",
			"server": "edge.example.com",
			"server_port": 443,
			"uuid": "11111111-2222-3333-4444-555555555555",
			"flow": "xtls-rprx-vision",
			"tls": {
				"enabled": true,
				"server_name": "www.microsoft.com",
				"utls": {"enabled": true, "fingerprint": "chrome"},
				"reality": {"enabled": true, "public_key": "pub-key-123", "short_id": "abcd1234"}
			}
		}`)
		tag := "Provider/日本 01 (10Gbps)"
		exp, err := ExportNode(raw, tag)
		if err != nil {
			t.Fatalf("ExportNode error: %v", err)
		}
		if !exp.Exportable || exp.Protocol != "vless" {
			t.Fatalf("unexpected metadata: %+v", exp)
		}
		if !strings.HasPrefix(exp.URI, "vless://") {
			t.Fatalf("expected vless URI, got %q", exp.URI)
		}
		if exp.Base64 != base64.StdEncoding.EncodeToString([]byte(exp.URI)) {
			t.Fatalf("base64 mismatch")
		}
		parsedURL, err := url.Parse(exp.URI)
		if err != nil || parsedURL.Fragment != tag {
			t.Fatalf("url.Parse fragment = %q (err=%v), want %q", parsedURL.Fragment, err, tag)
		}

		for _, tc := range []struct {
			name string
			body string
		}{
			{"uri", exp.URI},
			{"base64", exp.Base64},
			{"clash", exp.ClashYAML},
			{"singbox", "[" + exp.SingboxJSON + "]"},
		} {
			m := assertRoundTripParse(t, tc.name, tc.body, "vless", tag)
			if m["uuid"] != "11111111-2222-3333-4444-555555555555" || m["flow"] != "xtls-rprx-vision" {
				t.Fatalf("%s lost uuid/flow: %+v", tc.name, m)
			}
			tlsMap := m["tls"].(map[string]any)
			reality := tlsMap["reality"].(map[string]any)
			if reality["public_key"] != "pub-key-123" || reality["short_id"] != "abcd1234" {
				t.Fatalf("%s lost reality opts: %+v", tc.name, reality)
			}
		}
	})

	t.Run("ws-early-data", func(t *testing.T) {
		raw := json.RawMessage(`{
			"type": "vless",
			"server": "2001:db8::1",
			"server_port": 8443,
			"uuid": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			"tls": {"enabled": true, "server_name": "cdn.example.com", "insecure": true},
			"transport": {
				"type": "ws",
				"path": "/ws",
				"headers": {"Host": "cdn.example.com"},
				"max_early_data": 2048,
				"early_data_header_name": "Sec-WebSocket-Protocol"
			}
		}`)
		exp, err := ExportNode(raw, "sub/IPv6-WS")
		if err != nil {
			t.Fatalf("ExportNode error: %v", err)
		}
		if !strings.Contains(exp.URI, "[2001:db8::1]:8443") {
			t.Fatalf("expected bracketed IPv6 host in URI, got %q", exp.URI)
		}
		m := assertRoundTripParse(t, "uri", exp.URI, "vless", "sub/IPv6-WS")
		tr := m["transport"].(map[string]any)
		if tr["type"] != "ws" || tr["path"] != "/ws" || tr["max_early_data"] != float64(2048) {
			t.Fatalf("ws early data did not round-trip: %+v", tr)
		}
		assertRoundTripParse(t, "clash", exp.ClashYAML, "vless", "sub/IPv6-WS")
	})

	t.Run("httpupgrade-clash-mihomo", func(t *testing.T) {
		raw := json.RawMessage(`{
			"type": "vless",
			"server": "up.example.com",
			"server_port": 443,
			"uuid": "11111111-2222-3333-4444-555555555555",
			"tls": {"enabled": true, "server_name": "up.example.com"},
			"transport": {"type": "httpupgrade", "path": "/upgrade", "host": "host.example.com"}
		}`)
		exp, err := ExportNode(raw, "sub/Upgrade")
		if err != nil {
			t.Fatalf("ExportNode error: %v", err)
		}
		m := assertRoundTripParse(t, "uri", exp.URI, "vless", "sub/Upgrade")
		tr := m["transport"].(map[string]any)
		if tr["type"] != "httpupgrade" || tr["path"] != "/upgrade" || tr["host"] != "host.example.com" {
			t.Fatalf("httpupgrade URI did not round-trip: %+v", tr)
		}
		if !strings.Contains(exp.ClashYAML, "v2ray-http-upgrade: true") {
			t.Fatalf("expected Mihomo v2ray-http-upgrade in Clash YAML:\n%s", exp.ClashYAML)
		}
	})
}

func TestExportNode_VMessTrojanSSHy2(t *testing.T) {
	cases := []struct {
		name     string
		wantType string
		tag      string
		raw      string
	}{
		{
			name:     "vmess-ws-tls",
			wantType: "vmess",
			tag:      "sub/HK-VMess",
			raw: `{
				"type": "vmess",
				"server": "vmess.example.com",
				"server_port": 443,
				"uuid": "22222222-3333-4444-5555-666666666666",
				"alter_id": 0,
				"security": "auto",
				"tls": {"enabled": true, "server_name": "vmess.example.com", "insecure": true},
				"transport": {"type": "ws", "path": "/vm", "headers": {"Host": "ws.example.com"}}
			}`,
		},
		{
			name:     "trojan-grpc",
			wantType: "trojan",
			tag:      "sub/SG-Trojan",
			raw: `{
				"type": "trojan",
				"server": "trojan.example.com",
				"server_port": 443,
				"password": "s3cr3t+pass/word",
				"tls": {"enabled": true, "server_name": "trojan.example.com", "alpn": ["h2"]},
				"transport": {"type": "grpc", "service_name": "tun"}
			}`,
		},
		{
			name:     "shadowsocks-obfs",
			wantType: "shadowsocks",
			tag:      "sub/US-SS",
			raw: `{
				"type": "shadowsocks",
				"server": "198.51.100.10",
				"server_port": 8388,
				"method": "aes-256-gcm",
				"password": "my-ss-password",
				"plugin": "obfs-local",
				"plugin_opts": "obfs=http;obfs-host=bing.com"
			}`,
		},
		{
			name:     "hysteria2-full",
			wantType: "hysteria2",
			tag:      "sub/DE-Hy2",
			raw: `{
				"type": "hysteria2",
				"server": "hy2.example.com",
				"server_port": 443,
				"server_ports": ["20000:30000"],
				"password": "hy2-password",
				"up_mbps": 50,
				"down_mbps": 200,
				"hop_interval": "30s",
				"obfs": {"type": "salamander", "password": "obfs-secret"},
				"tls": {"enabled": true, "server_name": "hy2.example.com", "insecure": true}
			}`,
		},
		{
			name:     "socks5-auth",
			wantType: "socks",
			tag:      "sub/Local-Socks",
			raw: `{
				"type": "socks",
				"server": "198.51.100.20",
				"server_port": 1080,
				"username": "alice",
				"password": "p@ss:word"
			}`,
		},
		{
			name:     "https-proxy",
			wantType: "http",
			tag:      "sub/HTTPS",
			raw: `{
				"type": "http",
				"server": "proxy.example.com",
				"server_port": 8443,
				"username": "bob",
				"password": "secret",
				"tls": {"enabled": true, "server_name": "sni.example.com", "insecure": true}
			}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exp, err := ExportNode(json.RawMessage(tc.raw), tc.tag)
			if err != nil {
				t.Fatalf("ExportNode error: %v", err)
			}
			if !exp.Exportable || exp.URI == "" || exp.Base64 == "" || exp.ClashYAML == "" || exp.SingboxJSON == "" {
				t.Fatalf("missing exported formats: %+v", exp)
			}
			assertRoundTripParse(t, "uri", exp.URI, tc.wantType, tc.tag)
			assertRoundTripParse(t, "base64", exp.Base64, tc.wantType, tc.tag)
			assertRoundTripParse(t, "clash", exp.ClashYAML, tc.wantType, tc.tag)
			assertRoundTripParse(t, "singbox", "["+exp.SingboxJSON+"]", tc.wantType, tc.tag)
		})
	}
}

func TestExportNode_MieruTUICAnyTLSWireGuard(t *testing.T) {
	t.Run("mieru-clash-and-singbox-only", func(t *testing.T) {
		raw := json.RawMessage(`{
			"type": "mieru",
			"server": "198.51.100.5",
			"server_port": 2012,
			"transport": "tcp",
			"username": "u1",
			"password": "p1",
			"handshake_mode": "HANDSHAKE_NO_WAIT",
			"multiplexing": "MULTIPLEXING_HIGH"
		}`)
		exp, err := ExportNode(raw, "sub/Mieru-01")
		if err != nil {
			t.Fatalf("ExportNode error: %v", err)
		}
		if !exp.Exportable {
			t.Fatalf("expected exportable mieru")
		}
		if exp.URI != "" || exp.Base64 != "" {
			t.Fatalf("expected no URI/Base64 for mieru, got uri=%q", exp.URI)
		}
		if exp.UnsupportedReasons["uri"] == "" {
			t.Fatalf("expected unsupported reason for mieru uri")
		}
		m := assertRoundTripParse(t, "clash", exp.ClashYAML, "mieru", "sub/Mieru-01")
		if m["handshake_mode"] != "HANDSHAKE_NO_WAIT" || m["multiplexing"] != "MULTIPLEXING_HIGH" {
			t.Fatalf("mieru clash round-trip lost options: %+v", m)
		}
		assertRoundTripParse(t, "singbox", "["+exp.SingboxJSON+"]", "mieru", "sub/Mieru-01")
	})

	t.Run("tuic-anytls-wireguard", func(t *testing.T) {
		for _, tc := range []struct {
			wantType   string
			uriPrefix  string
			raw        string
		}{
			{
				wantType:  "tuic",
				uriPrefix: "tuic://",
				raw: `{
					"type": "tuic",
					"server": "tuic.example.com",
					"server_port": 443,
					"uuid": "11111111-2222-3333-4444-555555555555",
					"password": "pw",
					"congestion_control": "bbr",
					"udp_relay_mode": "native",
					"zero_rtt_handshake": true,
					"heartbeat": "10s",
					"tls": {"enabled": true, "server_name": "tuic.example.com", "alpn": ["h3"]}
				}`,
			},
			{
				wantType:  "anytls",
				uriPrefix: "anytls://",
				raw: `{
					"type": "anytls",
					"server": "any.example.com",
					"server_port": 443,
					"password": "secret",
					"idle_session_check_interval": "30s",
					"idle_session_timeout": "60s",
					"min_idle_session": 2,
					"tls": {"enabled": true, "server_name": "any.example.com", "utls": {"enabled": true, "fingerprint": "chrome"}}
				}`,
			},
			{
				wantType:  "wireguard",
				uriPrefix: "wireguard://",
				raw: `{
					"type": "wireguard",
					"private_key": "priv-key",
					"local_address": ["172.16.0.2/32", "2606:4700:110::2/128"],
					"mtu": 1280,
					"peers": [{
						"server": "engage.cloudflareclient.com",
						"server_port": 2408,
						"public_key": "pub-key",
						"reserved": [1, 2, 3]
					}]
				}`,
			},
		} {
			exp, err := ExportNode(json.RawMessage(tc.raw), "sub/"+tc.wantType)
			if err != nil {
				t.Fatalf("%s export error: %v", tc.wantType, err)
			}
			if !strings.HasPrefix(exp.URI, tc.uriPrefix) {
				t.Fatalf("%s URI = %q, want prefix %q", tc.wantType, exp.URI, tc.uriPrefix)
			}
			if exp.Base64 != base64.StdEncoding.EncodeToString([]byte(exp.URI)) {
				t.Fatalf("%s base64 mismatch", tc.wantType)
			}
			// Verify Clash YAML is valid YAML and round-trips cleanly.
			var doc map[string]any
			if err := yaml.Unmarshal([]byte(exp.ClashYAML), &doc); err != nil {
				t.Fatalf("%s invalid clash yaml: %v\n%s", tc.wantType, err, exp.ClashYAML)
			}
			assertRoundTripParse(t, tc.wantType+"-clash", exp.ClashYAML, tc.wantType, "sub/"+tc.wantType)
			assertRoundTripParse(t, tc.wantType+"-singbox", "["+exp.SingboxJSON+"]", tc.wantType, "sub/"+tc.wantType)
		}
	})
}

func TestExportNode_ResinWarpNotExportable(t *testing.T) {
	raw := json.RawMessage(`{"type":"resin-warp","parent_hash":"0123456789abcdef0123456789abcdef","family":"ipv4","slot":1,"generation":1}`)
	exp, err := ExportNode(raw, "WARP/parent-ipv4-1")
	if err != nil {
		t.Fatalf("ExportNode error: %v", err)
	}
	if exp.Exportable {
		t.Fatalf("expected resin-warp to not be exportable: %+v", exp)
	}
	if exp.URI != "" || exp.ClashYAML != "" || exp.Base64 != "" || exp.SingboxJSON != "" {
		t.Fatalf("expected empty formats for resin-warp: %+v", exp)
	}
	if exp.UnsupportedReasons["all"] == "" {
		t.Fatalf("expected unsupported reason for resin-warp")
	}
}
