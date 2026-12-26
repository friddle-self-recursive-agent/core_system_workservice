package apiserver

// tunableSurfacesFields 远程界面策略（spec.runtime.surfaces——Surface Manager 每次
// 受理/attach 现读，热刷新零重启）。
func tunableSurfacesFields() []tunableField {
	one := 1
	return []tunableField{
		{Path: "surfaces.enabled", Section: "surfaces", LeafPath: "enabled", Type: "bool", HotReload: true,
			Desc: "远程界面总开关（关闭后新请求返回 policy_denied）"},
		{Path: "surfaces.ttl", Section: "surfaces", LeafPath: "ttl", Type: "duration", HotReload: true,
			Desc: "界面实例默认有效期（超过后自动过期并释放宿主资源）"},
		{Path: "surfaces.ticketTTL", Section: "surfaces", LeafPath: "ticketTTL", Type: "duration", HotReload: true,
			Desc: "viewer 票据有效期（停留不超过界面自身有效期）"},
		{Path: "surfaces.maxActivePerRun", Section: "surfaces", LeafPath: "maxActivePerRun", Type: "int", Min: &one, HotReload: true,
			Desc: "同一运行同时活动的界面上限"},
		{Path: "surfaces.singleController", Section: "surfaces", LeafPath: "singleController", Type: "bool", HotReload: true,
			Desc: "同一时刻只允许一个控制者（其他 viewer 只读观察）"},
		{Path: "surfaces.allowTakeover", Section: "surfaces", LeafPath: "allowTakeover", Type: "bool", HotReload: true,
			Desc: "允许用户接管/交回控制权"},
		{Path: "surfaces.open.default", Section: "surfaces", LeafPath: "open.default", Type: "enum",
			Enum: []string{"card", "modal", "newTab", "deny"}, HotReload: true,
			Desc: "远程打开页面默认呈现方式（card|modal|newTab|deny）"},
		{Path: "surfaces.open.autoPopup", Section: "surfaces", LeafPath: "open.autoPopup", Type: "enum",
			Enum: []string{"never", "trusted", "any"}, HotReload: true,
			Desc: "自动弹窗策略（never|trusted|any；external 连接器默认始终不自动弹）"},
		{Path: "surfaces.open.requireUserGesture", Section: "surfaces", LeafPath: "open.requireUserGesture", Type: "bool", HotReload: true,
			Desc: "外部链接与弹窗是否要求用户点击后打开"},
		{Path: "surfaces.open.blockPrivateNetwork", Section: "surfaces", LeafPath: "open.blockPrivateNetwork", Type: "bool", HotReload: true,
			Desc: "禁止外跳运行私有网段/回环地址"},
		{Path: "surfaces.open.displayDestination", Section: "surfaces", LeafPath: "open.displayDestination", Type: "bool", HotReload: true,
			Desc: "外跳前显示真实目的域"},
		{Path: "surfaces.trust.externalConnector.autoPopup", Section: "surfaces", LeafPath: "trust.externalConnector.autoPopup", Type: "bool", HotReload: true,
			Desc: "external 连接器是否允许自动弹窗（默认 false；通常保持关闭）"},
	}
}
