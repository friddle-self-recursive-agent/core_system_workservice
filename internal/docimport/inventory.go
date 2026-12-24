package docimport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"gopkg.in/yaml.v3"
)

type sourceFacts struct {
	Category string   `yaml:"category"`
	Sections []string `yaml:"sections,omitempty"`
	Records  []record `yaml:"records,omitempty"`
	Refs     []string `yaml:"refs,omitempty"`
}

type record struct {
	Kind        string   `yaml:"kind"`
	Name        string   `yaml:"name"`
	Endpoint    string   `yaml:"endpoint,omitempty"`
	Environment string   `yaml:"environment,omitempty"`
	Namespace   string   `yaml:"namespace,omitempty"`
	Version     string   `yaml:"version,omitempty"`
	CloudID     string   `yaml:"cloudId,omitempty"`
	Region      string   `yaml:"region,omitempty"`
	Capacity    string   `yaml:"capacity,omitempty"`
	NodeCount   int      `yaml:"nodeCount,omitempty"`
	SecretRef   string   `yaml:"secretRef,omitempty"`
	Upstream    []string `yaml:"upstream,omitempty"`
	Table       int      `yaml:"table"`
	Row         int      `yaml:"row"`
}

var ipToken = regexp.MustCompile(`[0-9]+(?:\.[0-9]+){3}(?::[0-9]+)?`)
var resourceName = regexp.MustCompile(`^[\pL\pN][\pL\pN ._/-]{0,79}$`)
var plainVersion = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,31}$`)

func guideCategory(title, ext string) string {
	if ext == ".json" {
		return "diagram"
	}
	if ext == ".txt" || ext == ".ovpn" || credentialTitle.MatchString(title) {
		return "access-and-configuration"
	}
	title = strings.ToLower(title)
	switch {
	case containsWord(title, "备份", "恢复", "运维", "巡检", "故障", "回滚", "操作手册", "runbook"):
		return "runbook"
	case containsWord(title, "架构", "拓扑", "architecture"):
		return "topology"
	case containsWord(title, "集群", "资源", "清单", "服务器", "inventory"):
		return "inventory"
	case containsWord(title, "项目", "开发", "部署", "接入", "发布", "流程"):
		return "delivery-guide"
	case containsWord(title, "环境", "配置", "镜像", "监控", "服务"):
		return "service-guide"
	default:
		return "reference"
	}
}

func containsWord(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

func analyzePage(root *html.Node, title string) sourceFacts {
	facts := sourceFacts{Category: guideCategory(title, ".html")}
	table := 0
	environment := environmentOf(title)
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		switch node.DataAtom {
		case atom.Head, atom.Script, atom.Style, atom.Template, atom.Object, atom.Svg:
			return
		case atom.H1, atom.H2, atom.H3, atom.H4:
			text := strings.Join(strings.Fields(textOf(node)), " ")
			if explicit := environmentOf(text); explicit != "" {
				environment = explicit
			}
			if resourceName.MatchString(text) && !credentialText.MatchString(text) && !slices.Contains(facts.Sections, text) {
				facts.Sections = append(facts.Sections, text)
			}
		case atom.Table:
			table++
			items := readInventoryTable(node, table)
			for i := range items {
				if items[i].Environment == "" {
					items[i].Environment = environment
				}
			}
			facts.Records = append(facts.Records, items...)
			return
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(root)
	return facts
}

func environmentOf(text string) string {
	values := []struct{ label, name string }{
		{"预生产", "staging"}, {"预发", "staging"}, {"生产", "production"}, {"正式", "production"},
		{"测试", "test"}, {"开发", "development"}, {"演示", "demo"},
	}
	var found string
	for _, candidate := range values {
		if strings.Contains(text, candidate.label) {
			if found != "" && found != candidate.name {
				return ""
			}
			found = candidate.name
			text = strings.ReplaceAll(text, candidate.label, "")
		}
	}
	return found
}

func readInventoryTable(node *html.Node, number int) []record {
	var rows [][]string
	var visit func(*html.Node)
	visit = func(row *html.Node) {
		if row.DataAtom == atom.Tr {
			var cols []string
			for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
				if cell.DataAtom == atom.Td || cell.DataAtom == atom.Th {
					cols = append(cols, strings.Join(strings.Fields(textOf(cell)), " "))
				}
			}
			if len(cols) > 0 {
				rows = append(rows, cols)
			}
			return
		}
		for child := row.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
	}
	visit(node)
	if len(rows) < 2 {
		return nil
	}
	columns := make(map[string]int)
	for i, value := range rows[0] {
		column := inventoryColumn(value)
		if _, exists := columns[column]; column != "" && !exists {
			columns[column] = i
		}
	}
	var records []record
	for i, row := range rows[1:] {
		get := func(field string) string {
			column, ok := columns[field]
			if !ok || column >= len(row) {
				return ""
			}
			return row[column]
		}
		item := record{Table: number, Row: i + 2}
		address := get("internal-address")
		if address == "" || address == "-" || address == "—" {
			address = get("address")
		}
		switch {
		case get("cluster") != "" && (columnsHave(columns, "version", "nodes") || columnsHave(columns, "version", "nodeCount") || columnsHave(columns, "version", "address")):
			item.Kind, item.Name = "kubernetes", get("cluster")
			for node := range strings.FieldsSeq(strings.NewReplacer(",", " ", "，", " ", "、", " ", ";", " ", "；", " ").Replace(get("nodes"))) {
				if resourceName.MatchString(node) && !credentialText.MatchString(node) {
					item.Upstream = append(item.Upstream, node)
				}
			}
		case get("machine") != "" && address != "":
			item.Kind, item.Name = "machine", get("machine")
		case columnsHave(columns, "name", "hardware") && address != "":
			item.Kind, item.Name = "machine", get("name")
		case get("service") != "" && get("namespace") != "":
			item.Kind, item.Name = "service", get("service")
		case get("component") != "" && address != "":
			item.Kind, item.Name = "component", get("component")
		default:
			continue
		}
		if !resourceName.MatchString(item.Name) || credentialText.MatchString(item.Name) {
			continue
		}
		if value := get("namespace"); resourceName.MatchString(value) && !credentialText.MatchString(value) {
			item.Namespace = value
		}
		if value := get("environment"); resourceName.MatchString(value) && !credentialText.MatchString(value) {
			item.Environment = value
		}
		if value := get("version"); plainVersion.MatchString(value) {
			item.Version = value
		}
		if item.Kind == "machine" {
			item.Endpoint = sshEndpoint(address, get("port"))
			if item.Endpoint == "" {
				continue
			}
		} else {
			item.Endpoint = serviceEndpoint(address)
		}
		for _, field := range []struct {
			name  string
			value *string
		}{
			{"cloudId", &item.CloudID}, {"region", &item.Region}, {"hardware", &item.Capacity},
		} {
			if value := get(field.name); resourceName.MatchString(value) && !credentialText.MatchString(value) {
				*field.value = value
			}
		}
		if count, err := strconv.Atoi(get("nodeCount")); err == nil && count > 0 && count <= 100000 {
			item.NodeCount = count
		}
		records = append(records, item)
	}
	return records
}

func columnsHave(columns map[string]int, fields ...string) bool {
	for _, field := range fields {
		if _, ok := columns[field]; !ok {
			return false
		}
	}
	return true
}

func inventoryColumn(raw string) string {
	value := strings.ToLower(strings.Join(strings.Fields(raw), ""))
	if credentialText.MatchString(value) {
		return ""
	}
	switch {
	case slices.Contains([]string{"集群", "集群名", "集群名称", "cluster", "clustername"}, value):
		return "cluster"
	case slices.Contains([]string{"服务器", "服务器名", "服务器名称", "主机", "主机名", "机器", "机器名", "hostname", "host"}, value):
		return "machine"
	case slices.Contains([]string{"名称", "name"}, value):
		return "name"
	case slices.Contains([]string{"服务", "服务名", "服务名称", "应用", "应用名", "service", "servicename"}, value):
		return "service"
	case containsWord(value, "私网", "内网") && containsWord(value, "ip", "地址"):
		return "internal-address"
	case containsWord(value, "ssh地址", "内网", "公网", "ip地址", "管理地址", "连接地址") || slices.Contains([]string{"ip", "地址", "域名", "dns", "入口", "api地址", "访问地址", "endpoint"}, value):
		return "address"
	case containsWord(value, "cpu", "内存", "硬件", "核数", "规格"):
		return "hardware"
	case slices.Contains([]string{"实例id", "instanceid", "ecs实例id"}, value):
		return "cloudId"
	case slices.Contains([]string{"地域", "区域", "region", "机房"}, value):
		return "region"
	case slices.Contains([]string{"节点数", "节点数量", "nodecount"}, value):
		return "nodeCount"
	case containsWord(value, "命名空间", "namespace"):
		return "namespace"
	case containsWord(value, "版本", "version"):
		return "version"
	case containsWord(value, "环境", "environment"):
		return "environment"
	case slices.Contains([]string{"节点", "节点名称", "节点列表", "nodes", "宿主机", "上游机器"}, value):
		return "nodes"
	case slices.Contains([]string{"端口", "ssh端口", "sshport"}, value):
		return "port"
	case slices.Contains([]string{"组件", "中间件", "数据库", "数据库名", "component"}, value):
		return "component"
	default:
		return ""
	}
}

func serviceEndpoint(value string) string {
	value = strings.TrimSpace(value)
	if credentialText.MatchString(value) || value == "" || strings.ContainsAny(value, " \t\r\n") {
		return ""
	}
	if address, err := netip.ParseAddr(value); err == nil {
		return address.String()
	}
	full := value
	if !strings.Contains(full, "://") {
		full = "https://" + full
	}
	u, err := url.Parse(full)
	if err != nil || u.User != nil || u.Hostname() == "" ||
		u.Scheme != "https" && u.Scheme != "http" || !strings.Contains(u.Hostname(), ".") ||
		u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return u.String()
}

func sshEndpoint(address, port string) string {
	for _, token := range ipToken.FindAllString(address, -1) {
		host, explicitPort := token, port
		if h, p, err := net.SplitHostPort(token); err == nil {
			host, explicitPort = h, p
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsMulticast() {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(explicitPort)); err == nil && n > 0 && n <= 65535 {
			return "ssh://" + net.JoinHostPort(ip.String(), strconv.Itoa(n))
		}
		return "ssh://" + ip.String()
	}
	return ""
}

type inventorySource struct {
	document string
	records  []record
}

type providerInventory struct {
	Scope  string
	Name   string
	Kind   string
	Record record
	Refs   []string
	Remote []schemelib.ProviderSpecRemote
}

// inventoryObjects creates declared runtime Providers from explicit machine and cluster inventory rows.
// Service and component rows remain structured records until an existing service owner can be confirmed.
func (s *Service) inventoryObjects(ctx context.Context, scope string, sources []inventorySource) ([]*repository.Object, []string, error) {
	providers := make(map[string]*providerInventory)
	machinesByName := make(map[string]map[string]bool)
	for _, source := range sources {
		for _, item := range source.records {
			var key string
			switch item.Kind {
			case "machine":
				key = docID("machine", item.Endpoint)
				alias := strings.ToLower(item.Name)
				if machinesByName[alias] == nil {
					machinesByName[alias] = make(map[string]bool)
				}
				machinesByName[alias][key] = true
			case "kubernetes":
				key = docID("kubernetes", strings.ToLower(item.Environment)+"/"+strings.ToLower(item.Name))
			default:
				continue
			}
			if providers[key] == nil {
				providers[key] = &providerInventory{Scope: scope, Name: key, Kind: item.Kind, Record: item}
			}
			p := providers[key]
			ref := "Doc/" + scope + "/" + source.document
			if !slices.Contains(p.Refs, ref) {
				p.Refs = append(p.Refs, ref)
			}
			for _, upstream := range item.Upstream {
				if !slices.Contains(p.Record.Upstream, upstream) {
					p.Record.Upstream = append(p.Record.Upstream, upstream)
				}
			}
		}
	}
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	slices.Sort(names)
	var objects []*repository.Object
	var registered []string
	for _, name := range names {
		p := providers[name]
		registered = append(registered, "Provider/"+scope+"/"+name)
		if p.Kind == "kubernetes" {
			for _, alias := range p.Record.Upstream {
				candidates := machinesByName[strings.ToLower(alias)]
				if len(candidates) == 1 {
					for machine := range candidates {
						p.Remote = append(p.Remote, schemelib.ProviderSpecRemote{Provider: schemelib.KindProvider + "/" + scope + "/" + machine})
					}
				}
			}
		}
		spec := map[string]any{
			schemelib.ProviderFieldKind: "generic",
			schemelib.ProviderFieldConfig: map[string]any{
				"resourceType": p.Kind, "inventoryStatus": "unverified", "displayName": p.Record.Name,
				"environment": p.Record.Environment, "version": p.Record.Version, "sourceRefs": p.Refs,
				"upstreamLabels": p.Record.Upstream, "cloudId": p.Record.CloudID, "region": p.Record.Region,
				"capacity": p.Record.Capacity, "nodeCount": p.Record.NodeCount,
			},
		}
		if p.Kind == "machine" {
			delete(spec, schemelib.ProviderFieldKind)
			spec[schemelib.ProviderFieldType], spec[schemelib.ProviderFieldEndpoint] = "machine", p.Record.Endpoint
		}
		if len(p.Remote) > 0 {
			spec[schemelib.ProviderFieldRemote] = p.Remote
		}
		raw, err := yaml.Marshal(map[string]any{
			"apiVersion": "core/v1", "kind": schemelib.KindProvider,
			"metadata": map[string]any{"name": name, "scope": scope}, "spec": spec,
		})
		if err != nil {
			return nil, nil, err
		}
		o := &repository.Object{Kind: schemelib.KindProvider, Scope: scope, Name: name, Content: raw}
		_, err = s.Documents.Get(ctx, o.Kind, scope, name)
		if err == nil {
			// Importers never replace curated connection settings or credentials.
			continue
		}
		if !errors.Is(err, repository.ErrNotFound) {
			return nil, nil, err
		}
		objects = append(objects, o)
	}
	return objects, registered, nil
}
