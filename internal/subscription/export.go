package subscription

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ExportedNode contains single-node configurations formatted for common proxy clients.
type ExportedNode struct {
	Tag                string            `json:"tag"`
	Protocol           string            `json:"protocol"`
	Exportable         bool              `json:"exportable"`
	URI                string            `json:"uri,omitempty"`
	Base64             string            `json:"base64,omitempty"`
	ClashYAML          string            `json:"clash_yaml,omitempty"`
	SingboxJSON        string            `json:"singbox_json,omitempty"`
	UnsupportedReasons map[string]string `json:"unsupported_reasons,omitempty"`
}

type orderedYAMLField struct {
	key   string
	value any
}

// ExportNode converts a stored sing-box outbound JSON configuration into
// URI, Base64 (encoded URI), Clash/Mihomo YAML, and formatted sing-box JSON.
func ExportNode(rawOptions json.RawMessage, displayTag string) (ExportedNode, error) {
	if len(bytes.TrimSpace(rawOptions)) == 0 {
		return ExportedNode{}, fmt.Errorf("export: empty node options")
	}

	var outbound map[string]any
	dec := json.NewDecoder(bytes.NewReader(rawOptions))
	dec.UseNumber()
	if err := dec.Decode(&outbound); err != nil {
		return ExportedNode{}, fmt.Errorf("export: decode node options: %w", err)
	}
	if outbound == nil {
		return ExportedNode{}, fmt.Errorf("export: node options must be a JSON object")
	}

	protocol := strings.ToLower(strings.TrimSpace(getString(outbound, "type")))
	server := strings.TrimSpace(getString(outbound, "server"))
	port, _ := getUint(outbound, "server_port")
	tag := strings.TrimSpace(firstNonEmpty(displayTag, getString(outbound, "tag")))
	if tag == "" && protocol != "" && server != "" && port > 0 {
		tag = defaultTag("", protocol, server, port)
	}
	if tag == "" {
		tag = protocol
	}

	if protocol == "resin-warp" {
		return ExportedNode{
			Tag:        tag,
			Protocol:   protocol,
			Exportable: false,
			UnsupportedReasons: map[string]string{
				"all": "managed WARP exit is a runtime-only Resin node and cannot be exported directly",
			},
		}, nil
	}

	reasons := make(map[string]string)

	singboxJSON, err := marshalSingboxOutboundJSON(outbound, tag)
	if err != nil {
		return ExportedNode{}, fmt.Errorf("export: marshal sing-box json: %w", err)
	}

	uri, uriReason := exportOutboundURI(outbound, protocol, tag)
	base64Text := ""
	if uri != "" {
		base64Text = base64.StdEncoding.EncodeToString([]byte(uri))
	} else if uriReason != "" {
		reasons["uri"] = uriReason
		reasons["base64"] = uriReason
	}

	clashYAML, clashReason := exportOutboundClashYAML(outbound, protocol, tag)
	if clashYAML == "" && clashReason != "" {
		reasons["clash_yaml"] = clashReason
	}

	result := ExportedNode{
		Tag:         tag,
		Protocol:    protocol,
		Exportable:  true,
		URI:         uri,
		Base64:      base64Text,
		ClashYAML:   clashYAML,
		SingboxJSON: singboxJSON,
	}
	if len(reasons) > 0 {
		result.UnsupportedReasons = reasons
	}
	return result, nil
}

func marshalSingboxOutboundJSON(outbound map[string]any, tag string) (string, error) {
	cloned := make(map[string]any, len(outbound)+1)
	for k, v := range outbound {
		cloned[k] = v
	}
	if tag != "" {
		cloned["tag"] = tag
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cloned); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

func escapeURIFragment(tag string) string {
	return strings.ReplaceAll(url.PathEscape(tag), "+", "%2B")
}

func escapeURIUserPart(v string) string {
	return url.PathEscape(v)
}

func formatHostPort(server string, port uint64) string {
	return net.JoinHostPort(server, strconv.FormatUint(port, 10))
}

func formatQueryParams(params [][2]string) string {
	parts := make([]string, 0, len(params))
	for _, kv := range params {
		if kv[0] == "" || kv[1] == "" {
			continue
		}
		parts = append(parts, url.QueryEscape(kv[0])+"="+url.QueryEscape(kv[1]))
	}
	return strings.Join(parts, "&")
}

func exportOutboundURI(outbound map[string]any, protocol string, tag string) (string, string) {
	switch protocol {
	case "vless":
		return exportVLESSURI(outbound, tag)
	case "vmess":
		return exportVMessURI(outbound, tag)
	case "trojan":
		return exportTrojanURI(outbound, tag)
	case "shadowsocks":
		return exportShadowsocksURI(outbound, tag)
	case "hysteria2":
		return exportHysteria2URI(outbound, tag)
	case "hysteria":
		return exportHysteriaURI(outbound, tag)
	case "tuic":
		return exportTUICURI(outbound, tag)
	case "anytls":
		return exportAnyTLSURI(outbound, tag)
	case "socks":
		return exportSOCKSURI(outbound, tag)
	case "http":
		return exportHTTPURI(outbound, tag)
	case "wireguard":
		return exportWireGuardURI(outbound, tag)
	default:
		return "", fmt.Sprintf("protocol %q does not have a standard URI format", protocol)
	}
}

func extractTLSInfo(outbound map[string]any) (enabled bool, serverName string, insecure bool, alpn []string, fingerprint string, realityEnabled bool, realityPubKey string, realityShortID string, disableSNI bool, certPath string, certStr string, pinSHA256 []string) {
	tlsMap, ok := getMap(outbound, "tls")
	if !ok {
		return
	}
	if v, has := getBool(tlsMap, "enabled"); has {
		enabled = v
	}
	if !enabled {
		return
	}
	serverName = strings.TrimSpace(getString(tlsMap, "server_name"))
	insecure, _ = getBool(tlsMap, "insecure")
	disableSNI, _ = getBool(tlsMap, "disable_sni")
	alpn = getStringSlice(tlsMap, "alpn")
	if utlsMap, ok := getMap(tlsMap, "utls"); ok {
		utlsEnabled, hasEnabled := getBool(utlsMap, "enabled")
		if !hasEnabled || utlsEnabled {
			fingerprint = strings.TrimSpace(getString(utlsMap, "fingerprint"))
		}
	}
	if realityMap, ok := getMap(tlsMap, "reality"); ok {
		if rEnabled, has := getBool(realityMap, "enabled"); has && rEnabled {
			realityEnabled = true
			realityPubKey = strings.TrimSpace(getString(realityMap, "public_key"))
			realityShortID = strings.TrimSpace(getString(realityMap, "short_id"))
		}
	}
	certPath = strings.TrimSpace(getString(tlsMap, "certificate_path"))
	if certs := getStringSlice(tlsMap, "certificate"); len(certs) > 0 {
		certStr = strings.Join(certs, "\n")
	}
	pinSHA256 = getStringSlice(tlsMap, "certificate_public_key_sha256")
	return
}

func extractTransportInfo(outbound map[string]any) (transportType string, path string, host string, hosts []string, serviceName string, headers map[string]string, maxEarlyData uint64, earlyDataHeader string) {
	tr, ok := getMap(outbound, "transport")
	if !ok {
		return "", "", "", nil, "", nil, 0, ""
	}
	transportType = strings.ToLower(strings.TrimSpace(getString(tr, "type")))
	path = strings.TrimSpace(getString(tr, "path"))
	serviceName = strings.TrimSpace(getString(tr, "service_name"))
	if hList := getStringList(tr, "host"); len(hList) > 0 {
		hosts = hList
		host = hList[0]
	}
	if hdrMap, ok := getMap(tr, "headers"); ok && len(hdrMap) > 0 {
		headers = make(map[string]string, len(hdrMap))
		for k, v := range hdrMap {
			val := firstNonEmptyValue(v)
			if val != "" {
				headers[k] = val
				if host == "" && strings.EqualFold(k, "host") {
					host = val
				}
			}
		}
	}
	if ed, ok := getUint(tr, "max_early_data"); ok && ed > 0 {
		maxEarlyData = ed
		earlyDataHeader = strings.TrimSpace(getString(tr, "early_data_header_name"))
	}
	return
}

func formatWSPathWithEarlyData(path string, maxEarlyData uint64, earlyDataHeader string) string {
	base := path
	if maxEarlyData == 0 {
		return base
	}
	if base == "" {
		base = "/"
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	out := base + sep + "ed=" + strconv.FormatUint(maxEarlyData, 10)
	if earlyDataHeader != "" && !strings.EqualFold(earlyDataHeader, "Sec-WebSocket-Protocol") {
		out += "&eh=" + url.QueryEscape(earlyDataHeader)
	}
	return out
}

func exportVLESSURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	uuid := strings.TrimSpace(getString(outbound, "uuid"))
	if server == "" || !ok || port == 0 || uuid == "" {
		return "", "missing required VLESS fields (server, server_port, uuid)"
	}

	params := [][2]string{{"encryption", "none"}}
	if flow := strings.TrimSpace(getString(outbound, "flow")); flow != "" {
		params = append(params, [2]string{"flow", flow})
	}

	tlsEnabled, sni, insecure, alpn, fp, realityEnabled, pbk, sid, _, _, _, _ := extractTLSInfo(outbound)
	switch {
	case tlsEnabled && realityEnabled:
		params = append(params, [2]string{"security", "reality"})
	case tlsEnabled:
		params = append(params, [2]string{"security", "tls"})
	default:
		params = append(params, [2]string{"security", "none"})
	}
	if tlsEnabled {
		if sni != "" {
			params = append(params, [2]string{"sni", sni})
		}
		if fp != "" {
			params = append(params, [2]string{"fp", fp})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
		if insecure {
			params = append(params, [2]string{"allowInsecure", "1"})
		}
		if realityEnabled {
			if pbk != "" {
				params = append(params, [2]string{"pbk", pbk})
			}
			if sid != "" {
				params = append(params, [2]string{"sid", sid})
			}
		}
	}

	trType, path, host, hosts, serviceName, _, maxED, edHdr := extractTransportInfo(outbound)
	switch trType {
	case "", "tcp":
		params = append(params, [2]string{"type", "tcp"})
	case "ws":
		params = append(params, [2]string{"type", "ws"})
		if host != "" {
			params = append(params, [2]string{"host", host})
		}
		if wsPath := formatWSPathWithEarlyData(path, maxED, edHdr); wsPath != "" {
			params = append(params, [2]string{"path", wsPath})
		}
	case "grpc":
		params = append(params, [2]string{"type", "grpc"})
		if serviceName != "" {
			params = append(params, [2]string{"serviceName", serviceName})
		}
	case "http":
		params = append(params, [2]string{"type", "http"})
		if len(hosts) > 0 {
			params = append(params, [2]string{"host", strings.Join(hosts, ",")})
		}
		if path != "" {
			params = append(params, [2]string{"path", path})
		}
	case "httpupgrade":
		params = append(params, [2]string{"type", "httpupgrade"})
		if host != "" {
			params = append(params, [2]string{"host", host})
		}
		if path != "" {
			params = append(params, [2]string{"path", path})
		}
	case "quic":
		params = append(params, [2]string{"type", "quic"})
	default:
		params = append(params, [2]string{"type", trType})
	}

	uri := fmt.Sprintf("vless://%s@%s?%s", escapeURIUserPart(uuid), formatHostPort(server, port), formatQueryParams(params))
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportVMessURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	uuid := strings.TrimSpace(getString(outbound, "uuid"))
	if server == "" || !ok || port == 0 || uuid == "" {
		return "", "missing required VMess fields (server, server_port, uuid)"
	}

	alterID, _ := getUint(outbound, "alter_id")
	security := strings.TrimSpace(getString(outbound, "security"))
	if security == "" {
		security = "auto"
	}

	tlsEnabled, sni, insecure, alpn, fp, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
	trType, path, host, hosts, serviceName, _, maxED, edHdr := extractTransportInfo(outbound)

	netVal := "tcp"
	typeVal := "none"
	hostVal := ""
	pathVal := ""
	switch trType {
	case "", "tcp":
		netVal = "tcp"
	case "ws":
		netVal = "ws"
		hostVal = host
		pathVal = formatWSPathWithEarlyData(path, maxED, edHdr)
	case "grpc":
		netVal = "grpc"
		typeVal = "gun"
		pathVal = serviceName
	case "http":
		if tlsEnabled {
			netVal = "h2"
		} else {
			netVal = "tcp"
			typeVal = "http"
		}
		hostVal = strings.Join(hosts, ",")
		pathVal = path
	case "httpupgrade":
		netVal = "httpupgrade"
		hostVal = host
		pathVal = path
	case "quic":
		netVal = "quic"
	default:
		netVal = trType
	}

	payload := map[string]any{
		"v":    "2",
		"ps":   tag,
		"add":  server,
		"port": strconv.FormatUint(port, 10),
		"id":   uuid,
		"aid":  strconv.FormatUint(alterID, 10),
		"scy":  security,
		"net":  netVal,
		"type": typeVal,
		"host": hostVal,
		"path": pathVal,
		"tls":  "",
	}
	if tlsEnabled {
		payload["tls"] = "tls"
		if sni != "" {
			payload["sni"] = sni
		}
		if len(alpn) > 0 {
			payload["alpn"] = strings.Join(alpn, ",")
		}
		if fp != "" {
			payload["fp"] = fp
		}
		if insecure {
			payload["allowInsecure"] = 1
		}
	}

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Sprintf("marshal vmess payload: %v", err)
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(rawJSON), ""
}

func exportTrojanURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	password := strings.TrimSpace(getString(outbound, "password"))
	if server == "" || !ok || port == 0 || password == "" {
		return "", "missing required Trojan fields (server, server_port, password)"
	}

	var params [][2]string
	tlsEnabled, sni, insecure, alpn, fp, realityEnabled, pbk, sid, _, _, _, _ := extractTLSInfo(outbound)
	if tlsEnabled {
		if realityEnabled {
			params = append(params, [2]string{"security", "reality"})
		} else {
			params = append(params, [2]string{"security", "tls"})
		}
		if sni != "" {
			params = append(params, [2]string{"sni", sni})
		}
		if fp != "" {
			params = append(params, [2]string{"fp", fp})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
		if insecure {
			params = append(params, [2]string{"allowInsecure", "1"})
		}
		if realityEnabled {
			if pbk != "" {
				params = append(params, [2]string{"pbk", pbk})
			}
			if sid != "" {
				params = append(params, [2]string{"sid", sid})
			}
		}
	}

	trType, path, host, hosts, serviceName, _, maxED, edHdr := extractTransportInfo(outbound)
	switch trType {
	case "", "tcp":
	case "ws":
		params = append(params, [2]string{"type", "ws"})
		if host != "" {
			params = append(params, [2]string{"host", host})
		}
		if wsPath := formatWSPathWithEarlyData(path, maxED, edHdr); wsPath != "" {
			params = append(params, [2]string{"path", wsPath})
		}
	case "grpc":
		params = append(params, [2]string{"type", "grpc"})
		if serviceName != "" {
			params = append(params, [2]string{"serviceName", serviceName})
		}
	case "http":
		params = append(params, [2]string{"type", "http"})
		if len(hosts) > 0 {
			params = append(params, [2]string{"host", strings.Join(hosts, ",")})
		}
		if path != "" {
			params = append(params, [2]string{"path", path})
		}
	case "httpupgrade":
		params = append(params, [2]string{"type", "httpupgrade"})
		if host != "" {
			params = append(params, [2]string{"host", host})
		}
		if path != "" {
			params = append(params, [2]string{"path", path})
		}
	default:
		params = append(params, [2]string{"type", trType})
	}

	uri := fmt.Sprintf("trojan://%s@%s", escapeURIUserPart(password), formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportShadowsocksURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	method := strings.TrimSpace(getString(outbound, "method"))
	password := strings.TrimSpace(getString(outbound, "password"))
	if server == "" || !ok || port == 0 || method == "" || password == "" {
		return "", "missing required Shadowsocks fields (server, server_port, method, password)"
	}

	userInfo := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + password))
	uri := fmt.Sprintf("ss://%s@%s", userInfo, formatHostPort(server, port))

	plugin := strings.TrimSpace(getString(outbound, "plugin"))
	pluginOpts := strings.TrimSpace(getString(outbound, "plugin_opts"))
	if plugin != "" {
		pluginSpec := plugin
		if pluginOpts != "" {
			pluginSpec += ";" + pluginOpts
		}
		uri += "?plugin=" + url.QueryEscape(pluginSpec)
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func hysteriaPortsToClashFormat(outbound map[string]any) string {
	rawPorts := getStringList(outbound, "server_ports")
	if len(rawPorts) == 0 {
		return ""
	}
	converted := make([]string, 0, len(rawPorts))
	for _, p := range rawPorts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		converted = append(converted, strings.ReplaceAll(p, ":", "-"))
	}
	return strings.Join(converted, ",")
}

func exportHysteria2URI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	password := strings.TrimSpace(getString(outbound, "password"))
	if server == "" || !ok || port == 0 || password == "" {
		return "", "missing required Hysteria2 fields (server, server_port, password)"
	}

	var params [][2]string
	tlsEnabled, sni, insecure, alpn, fp, _, _, _, _, _, _, pinSHA256 := extractTLSInfo(outbound)
	if tlsEnabled {
		if sni != "" {
			params = append(params, [2]string{"sni", sni})
		}
		if insecure {
			params = append(params, [2]string{"insecure", "1"})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
		if fp != "" {
			params = append(params, [2]string{"fp", fp})
		}
		if len(pinSHA256) > 0 {
			params = append(params, [2]string{"pinSHA256", strings.Join(pinSHA256, ",")})
		}
	}
	if obfsMap, ok := getMap(outbound, "obfs"); ok {
		if obfsType := strings.TrimSpace(getString(obfsMap, "type")); obfsType != "" {
			params = append(params, [2]string{"obfs", obfsType})
			if obfsPassword := strings.TrimSpace(getString(obfsMap, "password")); obfsPassword != "" {
				params = append(params, [2]string{"obfs-password", obfsPassword})
			}
		}
	}
	if mport := hysteriaPortsToClashFormat(outbound); mport != "" {
		params = append(params, [2]string{"mport", mport})
	}
	if upMbps, ok := getUint(outbound, "up_mbps"); ok && upMbps > 0 {
		params = append(params, [2]string{"upmbps", strconv.FormatUint(upMbps, 10)})
	}
	if downMbps, ok := getUint(outbound, "down_mbps"); ok && downMbps > 0 {
		params = append(params, [2]string{"downmbps", strconv.FormatUint(downMbps, 10)})
	}
	if hop := strings.TrimSpace(getString(outbound, "hop_interval")); hop != "" {
		params = append(params, [2]string{"hopInterval", hop})
	}

	uri := fmt.Sprintf("hysteria2://%s@%s/", escapeURIUserPart(password), formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func extractRateMbpsNumber(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	fields := strings.Fields(trimmed)
	if len(fields) > 0 {
		if _, err := strconv.ParseFloat(fields[0], 64); err == nil {
			return fields[0]
		}
	}
	return trimmed
}

func exportHysteriaURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	if server == "" || !ok || port == 0 {
		return "", "missing required Hysteria fields (server, server_port)"
	}

	var params [][2]string
	if network := strings.TrimSpace(getString(outbound, "network")); network != "" {
		params = append(params, [2]string{"protocol", network})
	}
	if auth := strings.TrimSpace(firstNonEmpty(getString(outbound, "auth_str"), getString(outbound, "auth"))); auth != "" {
		params = append(params, [2]string{"auth", auth})
	}
	if up := extractRateMbpsNumber(firstNonEmpty(getString(outbound, "up"), getString(outbound, "up_mbps"))); up != "" {
		params = append(params, [2]string{"upmbps", up})
	}
	if down := extractRateMbpsNumber(firstNonEmpty(getString(outbound, "down"), getString(outbound, "down_mbps"))); down != "" {
		params = append(params, [2]string{"downmbps", down})
	}
	if obfs := strings.TrimSpace(getString(outbound, "obfs")); obfs != "" {
		params = append(params, [2]string{"obfs", "xplus"})
		params = append(params, [2]string{"obfsParam", obfs})
	}
	tlsEnabled, sni, insecure, alpn, _, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
	if tlsEnabled {
		if sni != "" {
			params = append(params, [2]string{"peer", sni})
		}
		if insecure {
			params = append(params, [2]string{"insecure", "1"})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
	}

	uri := fmt.Sprintf("hysteria://%s", formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportTUICURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	uuid := strings.TrimSpace(getString(outbound, "uuid"))
	if server == "" || !ok || port == 0 || uuid == "" {
		return "", "missing required TUIC fields (server, server_port, uuid)"
	}

	userPart := escapeURIUserPart(uuid)
	if password := strings.TrimSpace(getString(outbound, "password")); password != "" {
		userPart += ":" + escapeURIUserPart(password)
	}

	var params [][2]string
	if cc := strings.TrimSpace(getString(outbound, "congestion_control")); cc != "" {
		params = append(params, [2]string{"congestion_control", cc})
	}
	if relay := strings.TrimSpace(getString(outbound, "udp_relay_mode")); relay != "" {
		params = append(params, [2]string{"udp_relay_mode", relay})
	}
	tlsEnabled, sni, insecure, alpn, _, _, _, _, disableSNI, _, _, _ := extractTLSInfo(outbound)
	if tlsEnabled {
		if sni != "" {
			params = append(params, [2]string{"sni", sni})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
		if insecure {
			params = append(params, [2]string{"allow_insecure", "1"})
		}
		if disableSNI {
			params = append(params, [2]string{"disable_sni", "1"})
		}
	}

	uri := fmt.Sprintf("tuic://%s@%s", userPart, formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportAnyTLSURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	password := strings.TrimSpace(getString(outbound, "password"))
	if server == "" || !ok || port == 0 || password == "" {
		return "", "missing required AnyTLS fields (server, server_port, password)"
	}

	var params [][2]string
	tlsEnabled, sni, insecure, alpn, fp, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
	if tlsEnabled {
		if sni != "" {
			params = append(params, [2]string{"sni", sni})
		}
		if insecure {
			params = append(params, [2]string{"insecure", "1"})
		}
		if len(alpn) > 0 {
			params = append(params, [2]string{"alpn", strings.Join(alpn, ",")})
		}
		if fp != "" {
			params = append(params, [2]string{"fp", fp})
		}
	}

	uri := fmt.Sprintf("anytls://%s@%s/", escapeURIUserPart(password), formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportSOCKSURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	if server == "" || !ok || port == 0 {
		return "", "missing required SOCKS fields (server, server_port)"
	}

	scheme := "socks5"
	switch strings.ToLower(strings.TrimSpace(getString(outbound, "version"))) {
	case "4":
		scheme = "socks4"
	case "4a":
		scheme = "socks4a"
	}

	auth := ""
	username := strings.TrimSpace(getString(outbound, "username"))
	password := getString(outbound, "password")
	if username != "" {
		auth = escapeURIUserPart(username)
		if password != "" {
			auth += ":" + escapeURIUserPart(password)
		}
		auth += "@"
	}

	uri := fmt.Sprintf("%s://%s%s", scheme, auth, formatHostPort(server, port))
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func exportHTTPURI(outbound map[string]any, tag string) (string, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, ok := getUint(outbound, "server_port")
	if server == "" || !ok || port == 0 {
		return "", "missing required HTTP fields (server, server_port)"
	}

	tlsEnabled, sni, insecure, _, _, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
	scheme := "http"
	var params [][2]string
	if tlsEnabled {
		scheme = "https"
		if sni != "" && sni != server {
			params = append(params, [2]string{"sni", sni})
		}
		if insecure {
			params = append(params, [2]string{"allowInsecure", "1"})
		}
	}

	auth := ""
	username := strings.TrimSpace(getString(outbound, "username"))
	password := getString(outbound, "password")
	if username != "" {
		auth = escapeURIUserPart(username)
		if password != "" {
			auth += ":" + escapeURIUserPart(password)
		}
		auth += "@"
	}

	uri := fmt.Sprintf("%s://%s%s", scheme, auth, formatHostPort(server, port))
	if q := formatQueryParams(params); q != "" {
		uri += "?" + q
	}
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

func extractWireGuardFields(outbound map[string]any) (server string, port uint64, privateKey string, publicKey string, preSharedKey string, localAddresses []string, reserved []int, mtu uint64) {
	server = strings.TrimSpace(getString(outbound, "server"))
	port, _ = getUint(outbound, "server_port")
	privateKey = strings.TrimSpace(getString(outbound, "private_key"))
	publicKey = strings.TrimSpace(getString(outbound, "peer_public_key"))
	preSharedKey = strings.TrimSpace(getString(outbound, "pre_shared_key"))
	localAddresses = getStringList(outbound, "local_address", "address")
	reserved, _ = getUint8Array(outbound, "reserved")
	mtu, _ = getUint(outbound, "mtu")

	if peers := getMapSlice(outbound, "peers"); len(peers) > 0 {
		peer := peers[0]
		if server == "" {
			server = strings.TrimSpace(firstNonEmpty(getString(peer, "server"), getString(peer, "address")))
		}
		if port == 0 {
			port, _ = getUint(peer, "server_port", "port")
		}
		if publicKey == "" {
			publicKey = strings.TrimSpace(getString(peer, "public_key"))
		}
		if preSharedKey == "" {
			preSharedKey = strings.TrimSpace(getString(peer, "pre_shared_key"))
		}
		if len(reserved) == 0 {
			reserved, _ = getUint8Array(peer, "reserved")
		}
	}
	return
}

func exportWireGuardURI(outbound map[string]any, tag string) (string, string) {
	server, port, privateKey, publicKey, preSharedKey, localAddresses, reserved, mtu := extractWireGuardFields(outbound)
	if server == "" || port == 0 || privateKey == "" || publicKey == "" {
		return "", "missing required WireGuard fields (server, server_port, private_key, public_key)"
	}

	var params [][2]string
	params = append(params, [2]string{"publickey", publicKey})
	if len(localAddresses) > 0 {
		params = append(params, [2]string{"address", strings.Join(localAddresses, ",")})
	}
	if mtu > 0 {
		params = append(params, [2]string{"mtu", strconv.FormatUint(mtu, 10)})
	}
	if len(reserved) == 3 {
		params = append(params, [2]string{
			"reserved",
			fmt.Sprintf("%d,%d,%d", reserved[0], reserved[1], reserved[2]),
		})
	}
	if preSharedKey != "" {
		params = append(params, [2]string{"presharedkey", preSharedKey})
	}

	uri := fmt.Sprintf("wireguard://%s@%s/?%s", escapeURIUserPart(privateKey), formatHostPort(server, port), formatQueryParams(params))
	if tag != "" {
		uri += "#" + escapeURIFragment(tag)
	}
	return uri, ""
}

// ------------------------------------------------------------------
// Clash / Mihomo YAML export
// ------------------------------------------------------------------

func exportOutboundClashYAML(outbound map[string]any, protocol string, tag string) (string, string) {
	fields, reason := buildClashProxyFields(outbound, protocol, tag)
	if len(fields) == 0 {
		return "", reason
	}

	proxyNode, err := buildOrderedYAMLMapping(fields)
	if err != nil {
		return "", fmt.Sprintf("marshal clash yaml: %v", err)
	}

	root := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "proxies"},
			{Kind: yaml.SequenceNode, Content: []*yaml.Node{proxyNode}},
		},
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		_ = enc.Close()
		return "", fmt.Sprintf("encode clash yaml: %v", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Sprintf("close clash yaml encoder: %v", err)
	}
	return strings.TrimRight(buf.String(), "\n"), ""
}

func buildOrderedYAMLMapping(fields []orderedYAMLField) (*yaml.Node, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, field := range fields {
		var valNode yaml.Node
		switch v := field.value.(type) {
		case []orderedYAMLField:
			child, err := buildOrderedYAMLMapping(v)
			if err != nil {
				return nil, err
			}
			valNode = *child
		default:
			if err := valNode.Encode(v); err != nil {
				return nil, err
			}
		}
		mapping.Content = append(mapping.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: field.key},
			&valNode,
		)
	}
	return mapping, nil
}

func appendClashDialFields(fields []orderedYAMLField, outbound map[string]any) []orderedYAMLField {
	if tfo, ok := getBool(outbound, "tcp_fast_open"); ok && tfo {
		fields = append(fields, orderedYAMLField{"tfo", true})
	}
	switch strings.ToLower(strings.TrimSpace(getString(outbound, "domain_strategy"))) {
	case "ipv4_only":
		fields = append(fields, orderedYAMLField{"ip-version", "ipv4"})
	case "ipv6_only":
		fields = append(fields, orderedYAMLField{"ip-version", "ipv6"})
	case "prefer_ipv4":
		fields = append(fields, orderedYAMLField{"ip-version", "ipv4-prefer"})
	case "prefer_ipv6":
		fields = append(fields, orderedYAMLField{"ip-version", "ipv6-prefer"})
	}
	return fields
}

func appendClashUDPField(fields []orderedYAMLField, outbound map[string]any) []orderedYAMLField {
	if strings.EqualFold(strings.TrimSpace(getString(outbound, "network")), "tcp") {
		return append(fields, orderedYAMLField{"udp", false})
	}
	return append(fields, orderedYAMLField{"udp", true})
}

func appendClashV2RayTransport(fields []orderedYAMLField, outbound map[string]any, tlsEnabled bool) []orderedYAMLField {
	trType, path, host, hosts, serviceName, headers, maxED, edHdr := extractTransportInfo(outbound)
	switch trType {
	case "", "tcp":
		return fields
	case "ws":
		fields = append(fields, orderedYAMLField{"network", "ws"})
		var wsOpts []orderedYAMLField
		if path != "" {
			wsOpts = append(wsOpts, orderedYAMLField{"path", path})
		}
		if len(headers) > 0 {
			wsOpts = append(wsOpts, orderedYAMLField{"headers", sortedHeaderFields(headers)})
		}
		if maxED > 0 {
			wsOpts = append(wsOpts, orderedYAMLField{"max-early-data", maxED})
			if edHdr != "" {
				wsOpts = append(wsOpts, orderedYAMLField{"early-data-header-name", edHdr})
			}
		}
		if len(wsOpts) > 0 {
			fields = append(fields, orderedYAMLField{"ws-opts", wsOpts})
		}
	case "httpupgrade":
		// Mihomo/Clash Meta implements HTTPUpgrade via ws-opts.v2ray-http-upgrade.
		fields = append(fields, orderedYAMLField{"network", "ws"})
		var wsOpts []orderedYAMLField
		if path != "" {
			wsOpts = append(wsOpts, orderedYAMLField{"path", path})
		}
		mergedHeaders := make(map[string]string, len(headers)+1)
		for k, v := range headers {
			mergedHeaders[k] = v
		}
		if host != "" {
			hasHost := false
			for k := range mergedHeaders {
				if strings.EqualFold(k, "host") {
					hasHost = true
					break
				}
			}
			if !hasHost {
				mergedHeaders["Host"] = host
			}
		}
		if len(mergedHeaders) > 0 {
			wsOpts = append(wsOpts, orderedYAMLField{"headers", sortedHeaderFields(mergedHeaders)})
		}
		wsOpts = append(wsOpts, orderedYAMLField{"v2ray-http-upgrade", true})
		fields = append(fields, orderedYAMLField{"ws-opts", wsOpts})
	case "grpc":
		fields = append(fields, orderedYAMLField{"network", "grpc"})
		if serviceName != "" {
			fields = append(fields, orderedYAMLField{"grpc-opts", []orderedYAMLField{{"grpc-service-name", serviceName}}})
		}
	case "http":
		if tlsEnabled {
			fields = append(fields, orderedYAMLField{"network", "h2"})
			var h2Opts []orderedYAMLField
			if len(hosts) > 0 {
				h2Opts = append(h2Opts, orderedYAMLField{"host", hosts})
			}
			if path != "" {
				h2Opts = append(h2Opts, orderedYAMLField{"path", path})
			}
			if len(h2Opts) > 0 {
				fields = append(fields, orderedYAMLField{"h2-opts", h2Opts})
			}
		} else {
			fields = append(fields, orderedYAMLField{"network", "http"})
			var httpOpts []orderedYAMLField
			if path != "" {
				httpOpts = append(httpOpts, orderedYAMLField{"path", []string{path}})
			}
			if len(hosts) > 0 {
				httpOpts = append(httpOpts, orderedYAMLField{"headers", []orderedYAMLField{{"Host", hosts}}})
			}
			if len(httpOpts) > 0 {
				fields = append(fields, orderedYAMLField{"http-opts", httpOpts})
			}
		}
	case "quic":
		fields = append(fields, orderedYAMLField{"network", "quic"})
	}
	return fields
}

func sortedHeaderFields(headers map[string]string) []orderedYAMLField {
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]orderedYAMLField, 0, len(keys))
	for _, k := range keys {
		out = append(out, orderedYAMLField{k, headers[k]})
	}
	return out
}

func appendClashTLSFields(fields []orderedYAMLField, outbound map[string]any, sniKey string, fpKey string, includeTLSFlag bool, includeReality bool) []orderedYAMLField {
	tlsEnabled, sni, insecure, alpn, fp, realityEnabled, pbk, sid, disableSNI, certPath, certStr, _ := extractTLSInfo(outbound)
	if !tlsEnabled {
		return fields
	}
	if includeTLSFlag {
		fields = append(fields, orderedYAMLField{"tls", true})
	}
	if sni != "" {
		fields = append(fields, orderedYAMLField{sniKey, sni})
	}
	if insecure {
		fields = append(fields, orderedYAMLField{"skip-cert-verify", true})
	}
	if disableSNI {
		fields = append(fields, orderedYAMLField{"disable-sni", true})
	}
	if len(alpn) > 0 {
		fields = append(fields, orderedYAMLField{"alpn", alpn})
	}
	if fp != "" && fpKey != "" {
		fields = append(fields, orderedYAMLField{fpKey, fp})
	}
	if includeReality && realityEnabled {
		var realityOpts []orderedYAMLField
		if pbk != "" {
			realityOpts = append(realityOpts, orderedYAMLField{"public-key", pbk})
		}
		if sid != "" {
			realityOpts = append(realityOpts, orderedYAMLField{"short-id", sid})
		}
		if len(realityOpts) > 0 {
			fields = append(fields, orderedYAMLField{"reality-opts", realityOpts})
		}
	}
	if certPath != "" {
		fields = append(fields, orderedYAMLField{"ca", certPath})
	}
	if certStr != "" {
		fields = append(fields, orderedYAMLField{"ca-str", certStr})
	}
	return fields
}

func parseDurationSeconds(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(trimmed); err == nil && n > 0 {
		return n, true
	}
	if d, err := time.ParseDuration(trimmed); err == nil && d > 0 {
		sec := int(d / time.Second)
		if sec > 0 {
			return sec, true
		}
	}
	return 0, false
}

func parseDurationMillis(raw string) (int, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(trimmed); err == nil && n > 0 {
		return n, true
	}
	if d, err := time.ParseDuration(trimmed); err == nil && d > 0 {
		ms := int(d / time.Millisecond)
		if ms > 0 {
			return ms, true
		}
	}
	return 0, false
}

func parseSSPluginToClash(plugin string, pluginOpts string) (string, []orderedYAMLField) {
	plugin = strings.TrimSpace(plugin)
	if plugin == "" {
		return "", nil
	}
	canonical := canonicalSSPluginName(plugin)
	parts := splitUnescaped(pluginOpts, ';')

	if canonical == "obfs-local" {
		var opts []orderedYAMLField
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			k, v, ok := cutUnescaped(part, '=')
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = strings.TrimSpace(v)
			switch k {
			case "obfs", "mode":
				if v != "" {
					opts = append(opts, orderedYAMLField{"mode", v})
				}
			case "obfs-host", "obfs_host", "host":
				if v != "" {
					opts = append(opts, orderedYAMLField{"host", v})
				}
			}
		}
		return "obfs", opts
	}

	var opts []orderedYAMLField
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := cutUnescaped(part, '=')
		if !ok {
			if strings.EqualFold(part, "tls") {
				opts = append(opts, orderedYAMLField{"tls", true})
			}
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch strings.ToLower(k) {
		case "tls":
			if b, ok := parseBoolValue(v); ok {
				opts = append(opts, orderedYAMLField{"tls", b})
			}
		case "mux":
			if b, ok := parseBoolValue(v); ok {
				opts = append(opts, orderedYAMLField{"mux", b})
			} else if n, err := strconv.Atoi(v); err == nil {
				opts = append(opts, orderedYAMLField{"mux", n > 0})
			}
		default:
			if v != "" {
				opts = append(opts, orderedYAMLField{k, v})
			}
		}
	}
	return plugin, opts
}

func buildClashProxyFields(outbound map[string]any, protocol string, tag string) ([]orderedYAMLField, string) {
	server := strings.TrimSpace(getString(outbound, "server"))
	port, hasPort := getUint(outbound, "server_port")

	switch protocol {
	case "vless":
		uuid := strings.TrimSpace(getString(outbound, "uuid"))
		if server == "" || !hasPort || port == 0 || uuid == "" {
			return nil, "missing required VLESS fields"
		}
		tlsEnabled, _, _, _, _, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "vless"},
			{"server", server},
			{"port", port},
			{"uuid", uuid},
		}
		if flow := strings.TrimSpace(getString(outbound, "flow")); flow != "" {
			fields = append(fields, orderedYAMLField{"flow", flow})
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashTLSFields(fields, outbound, "servername", "client-fingerprint", true, true)
		fields = appendClashV2RayTransport(fields, outbound, tlsEnabled)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "vmess":
		uuid := strings.TrimSpace(getString(outbound, "uuid"))
		if server == "" || !hasPort || port == 0 || uuid == "" {
			return nil, "missing required VMess fields"
		}
		alterID, _ := getUint(outbound, "alter_id")
		cipher := strings.TrimSpace(getString(outbound, "security"))
		if cipher == "" {
			cipher = "auto"
		}
		tlsEnabled, _, _, _, _, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "vmess"},
			{"server", server},
			{"port", port},
			{"uuid", uuid},
			{"alterId", alterID},
			{"cipher", cipher},
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashTLSFields(fields, outbound, "servername", "client-fingerprint", true, false)
		fields = appendClashV2RayTransport(fields, outbound, tlsEnabled)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "trojan":
		password := strings.TrimSpace(getString(outbound, "password"))
		if server == "" || !hasPort || port == 0 || password == "" {
			return nil, "missing required Trojan fields"
		}
		tlsEnabled, _, _, _, _, _, _, _, _, _, _, _ := extractTLSInfo(outbound)
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "trojan"},
			{"server", server},
			{"port", port},
			{"password", password},
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashTLSFields(fields, outbound, "sni", "client-fingerprint", false, true)
		fields = appendClashV2RayTransport(fields, outbound, tlsEnabled)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "shadowsocks":
		method := strings.TrimSpace(getString(outbound, "method"))
		password := strings.TrimSpace(getString(outbound, "password"))
		if server == "" || !hasPort || port == 0 || method == "" || password == "" {
			return nil, "missing required Shadowsocks fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "ss"},
			{"server", server},
			{"port", port},
			{"cipher", method},
			{"password", password},
		}
		fields = appendClashUDPField(fields, outbound)
		if plugin, pluginOpts := parseSSPluginToClash(getString(outbound, "plugin"), getString(outbound, "plugin_opts")); plugin != "" {
			fields = append(fields, orderedYAMLField{"plugin", plugin})
			if len(pluginOpts) > 0 {
				fields = append(fields, orderedYAMLField{"plugin-opts", pluginOpts})
			}
		}
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "hysteria2":
		password := strings.TrimSpace(getString(outbound, "password"))
		if server == "" || !hasPort || port == 0 || password == "" {
			return nil, "missing required Hysteria2 fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "hysteria2"},
			{"server", server},
			{"port", port},
		}
		if ports := hysteriaPortsToClashFormat(outbound); ports != "" {
			fields = append(fields, orderedYAMLField{"ports", ports})
		}
		fields = append(fields, orderedYAMLField{"password", password})
		if upMbps, ok := getUint(outbound, "up_mbps"); ok && upMbps > 0 {
			fields = append(fields, orderedYAMLField{"up", fmt.Sprintf("%d Mbps", upMbps)})
		}
		if downMbps, ok := getUint(outbound, "down_mbps"); ok && downMbps > 0 {
			fields = append(fields, orderedYAMLField{"down", fmt.Sprintf("%d Mbps", downMbps)})
		}
		if obfsMap, ok := getMap(outbound, "obfs"); ok {
			if obfsType := strings.TrimSpace(getString(obfsMap, "type")); obfsType != "" {
				fields = append(fields, orderedYAMLField{"obfs", obfsType})
				if obfsPassword := strings.TrimSpace(getString(obfsMap, "password")); obfsPassword != "" {
					fields = append(fields, orderedYAMLField{"obfs-password", obfsPassword})
				}
			}
		}
		if hopSec, ok := parseDurationSeconds(getString(outbound, "hop_interval")); ok {
			fields = append(fields, orderedYAMLField{"hop-interval", hopSec})
		}
		fields = appendClashTLSFields(fields, outbound, "sni", "fingerprint", false, false)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "hysteria":
		if server == "" || !hasPort || port == 0 {
			return nil, "missing required Hysteria fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "hysteria"},
			{"server", server},
			{"port", port},
		}
		if ports := hysteriaPortsToClashFormat(outbound); ports != "" {
			fields = append(fields, orderedYAMLField{"ports", ports})
		}
		if auth := strings.TrimSpace(firstNonEmpty(getString(outbound, "auth_str"), getString(outbound, "auth"))); auth != "" {
			fields = append(fields, orderedYAMLField{"auth-str", auth})
		}
		if up := strings.TrimSpace(getString(outbound, "up")); up != "" {
			fields = append(fields, orderedYAMLField{"up", up})
		} else if upMbps, ok := getUint(outbound, "up_mbps"); ok && upMbps > 0 {
			fields = append(fields, orderedYAMLField{"up", fmt.Sprintf("%d Mbps", upMbps)})
		}
		if down := strings.TrimSpace(getString(outbound, "down")); down != "" {
			fields = append(fields, orderedYAMLField{"down", down})
		} else if downMbps, ok := getUint(outbound, "down_mbps"); ok && downMbps > 0 {
			fields = append(fields, orderedYAMLField{"down", fmt.Sprintf("%d Mbps", downMbps)})
		}
		if obfs := strings.TrimSpace(getString(outbound, "obfs")); obfs != "" {
			fields = append(fields, orderedYAMLField{"obfs", obfs})
		}
		if network := strings.TrimSpace(getString(outbound, "network")); network != "" {
			fields = append(fields, orderedYAMLField{"protocol", network})
		}
		if rwc, ok := getUint(outbound, "recv_window_conn"); ok && rwc > 0 {
			fields = append(fields, orderedYAMLField{"recv-window-conn", rwc})
		}
		if rw, ok := getUint(outbound, "recv_window"); ok && rw > 0 {
			fields = append(fields, orderedYAMLField{"recv-window", rw})
		}
		if disableMTU, ok := getBool(outbound, "disable_mtu_discovery"); ok && disableMTU {
			fields = append(fields, orderedYAMLField{"disable_mtu_discovery", true})
		}
		if hopSec, ok := parseDurationSeconds(getString(outbound, "hop_interval")); ok {
			fields = append(fields, orderedYAMLField{"hop-interval", hopSec})
		}
		fields = appendClashTLSFields(fields, outbound, "sni", "fingerprint", false, false)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "tuic":
		uuid := strings.TrimSpace(getString(outbound, "uuid"))
		if server == "" || !hasPort || port == 0 || uuid == "" {
			return nil, "missing required TUIC fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "tuic"},
			{"server", server},
			{"port", port},
			{"uuid", uuid},
		}
		if password := strings.TrimSpace(getString(outbound, "password")); password != "" {
			fields = append(fields, orderedYAMLField{"password", password})
		}
		if cc := strings.TrimSpace(getString(outbound, "congestion_control")); cc != "" {
			fields = append(fields, orderedYAMLField{"congestion-controller", cc})
		}
		if relay := strings.TrimSpace(getString(outbound, "udp_relay_mode")); relay != "" {
			fields = append(fields, orderedYAMLField{"udp-relay-mode", relay})
		}
		if zrt, ok := getBool(outbound, "zero_rtt_handshake"); ok && zrt {
			fields = append(fields, orderedYAMLField{"reduce-rtt", true})
		}
		if hbMs, ok := parseDurationMillis(getString(outbound, "heartbeat")); ok {
			fields = append(fields, orderedYAMLField{"heartbeat-interval", hbMs})
		}
		fields = appendClashTLSFields(fields, outbound, "sni", "", false, false)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "anytls":
		password := strings.TrimSpace(getString(outbound, "password"))
		if server == "" || !hasPort || port == 0 || password == "" {
			return nil, "missing required AnyTLS fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "anytls"},
			{"server", server},
			{"port", port},
			{"password", password},
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashTLSFields(fields, outbound, "sni", "client-fingerprint", false, false)
		if sec, ok := parseDurationSeconds(getString(outbound, "idle_session_check_interval")); ok {
			fields = append(fields, orderedYAMLField{"idle-session-check-interval", sec})
		}
		if sec, ok := parseDurationSeconds(getString(outbound, "idle_session_timeout")); ok {
			fields = append(fields, orderedYAMLField{"idle-session-timeout", sec})
		}
		if minIdle, ok := getUint(outbound, "min_idle_session"); ok && minIdle > 0 {
			fields = append(fields, orderedYAMLField{"min-idle-session", minIdle})
		}
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "mieru":
		username := getString(outbound, "username")
		password := getString(outbound, "password")
		if server == "" || !hasPort || port == 0 || strings.TrimSpace(username) == "" || password == "" {
			return nil, "missing required Mieru fields"
		}
		transport := strings.ToUpper(strings.TrimSpace(getString(outbound, "transport")))
		if transport == "" {
			transport = "TCP"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "mieru"},
			{"server", server},
			{"port", port},
			{"transport", transport},
			{"username", username},
			{"password", password},
		}
		if hs := strings.ToUpper(strings.TrimSpace(getString(outbound, "handshake_mode"))); hs != "" {
			fields = append(fields, orderedYAMLField{"handshake-mode", hs})
		}
		if mux := strings.ToUpper(strings.TrimSpace(getString(outbound, "multiplexing"))); mux != "" {
			fields = append(fields, orderedYAMLField{"multiplexing", mux})
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "wireguard":
		wgServer, wgPort, privateKey, publicKey, preSharedKey, localAddresses, reserved, mtu := extractWireGuardFields(outbound)
		if wgServer == "" || wgPort == 0 || privateKey == "" || publicKey == "" {
			return nil, "missing required WireGuard fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "wireguard"},
			{"server", wgServer},
			{"port", wgPort},
			{"private-key", privateKey},
			{"public-key", publicKey},
		}
		var ipv4Addr, ipv6Addr string
		for _, addr := range localAddresses {
			addr = strings.TrimSpace(addr)
			if addr == "" {
				continue
			}
			clean := strings.TrimSuffix(strings.TrimSuffix(addr, "/32"), "/128")
			if strings.Contains(clean, ":") {
				if ipv6Addr == "" {
					ipv6Addr = clean
				}
			} else if ipv4Addr == "" {
				ipv4Addr = clean
			}
		}
		if ipv4Addr != "" {
			fields = append(fields, orderedYAMLField{"ip", ipv4Addr})
		}
		if ipv6Addr != "" {
			fields = append(fields, orderedYAMLField{"ipv6", ipv6Addr})
		}
		if preSharedKey != "" {
			fields = append(fields, orderedYAMLField{"pre-shared-key", preSharedKey})
		}
		if len(reserved) == 3 {
			fields = append(fields, orderedYAMLField{"reserved", reserved})
		}
		if mtu > 0 {
			fields = append(fields, orderedYAMLField{"mtu", mtu})
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "socks":
		version := strings.ToLower(strings.TrimSpace(getString(outbound, "version")))
		if version == "4" || version == "4a" {
			return nil, "Clash YAML does not support SOCKS4/SOCKS4a proxies"
		}
		if server == "" || !hasPort || port == 0 {
			return nil, "missing required SOCKS fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "socks5"},
			{"server", server},
			{"port", port},
		}
		if username := strings.TrimSpace(getString(outbound, "username")); username != "" {
			fields = append(fields, orderedYAMLField{"username", username})
		}
		if password := getString(outbound, "password"); password != "" {
			fields = append(fields, orderedYAMLField{"password", password})
		}
		fields = appendClashUDPField(fields, outbound)
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "http":
		if server == "" || !hasPort || port == 0 {
			return nil, "missing required HTTP fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "http"},
			{"server", server},
			{"port", port},
		}
		if username := strings.TrimSpace(getString(outbound, "username")); username != "" {
			fields = append(fields, orderedYAMLField{"username", username})
		}
		if password := getString(outbound, "password"); password != "" {
			fields = append(fields, orderedYAMLField{"password", password})
		}
		fields = appendClashTLSFields(fields, outbound, "sni", "", true, false)
		if hdrMap, ok := getMap(outbound, "headers"); ok && len(hdrMap) > 0 {
			flat := make(map[string]string, len(hdrMap))
			for k, v := range hdrMap {
				if val := firstNonEmptyValue(v); val != "" {
					flat[k] = val
				}
			}
			if len(flat) > 0 {
				fields = append(fields, orderedYAMLField{"headers", sortedHeaderFields(flat)})
			}
		}
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	case "ssh":
		if server == "" || !hasPort || port == 0 {
			return nil, "missing required SSH fields"
		}
		fields := []orderedYAMLField{
			{"name", tag},
			{"type", "ssh"},
			{"server", server},
			{"port", port},
		}
		if user := strings.TrimSpace(getString(outbound, "user")); user != "" {
			fields = append(fields, orderedYAMLField{"username", user})
		}
		if password := getString(outbound, "password"); password != "" {
			fields = append(fields, orderedYAMLField{"password", password})
		}
		if pk := strings.TrimSpace(getString(outbound, "private_key")); pk != "" {
			fields = append(fields, orderedYAMLField{"private-key", pk})
		}
		if pass := getString(outbound, "private_key_passphrase"); pass != "" {
			fields = append(fields, orderedYAMLField{"private-key-passphrase", pass})
		}
		if hk := getStringList(outbound, "host_key"); len(hk) > 0 {
			fields = append(fields, orderedYAMLField{"host-key", hk})
		}
		if hka := getStringList(outbound, "host_key_algorithms"); len(hka) > 0 {
			fields = append(fields, orderedYAMLField{"host-key-algorithms", hka})
		}
		if cv := strings.TrimSpace(getString(outbound, "client_version")); cv != "" {
			fields = append(fields, orderedYAMLField{"client-version", cv})
		}
		fields = appendClashDialFields(fields, outbound)
		return fields, ""

	default:
		return nil, fmt.Sprintf("protocol %q is not supported in Clash YAML export", protocol)
	}
}
