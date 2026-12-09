package protocol

// ProbeRequest 是 0x70000010 的 body（docs §3.3 / 03 速查 §2）。
type ProbeRequest struct {
	PhoneType   string `json:"phoneType"`
	PackageName string `json:"packageName"`
}

// ProbeReply 是 0x70000011 的 body。
//
// 车端源码写的是字符串 `"true"`；iOS 客户端 isAcceptedMDNSStatus 同时接受
// 字符串与布尔。默认发字符串以贴近原厂。
type ProbeReply struct {
	Status string `json:"status"`
}

// ExtraBandwidth 是 0x10690 的 body。
type ExtraBandwidth struct {
	USBSpeed  int `json:"usbSpeed"`
	WiFiSpeed int `json:"wifiSpeed"`
}

// AuthResult 是 0x20010 的 body（iOS 路径）。
type AuthResult struct {
	AuthOK bool `json:"authOk"`
}

// MirrorControl 是 0x20590 的 body；control 数值枚举真机未钉死。
type MirrorControl struct {
	Control int `json:"control"`
}

// ClientInfo 是车→手机 0x10010 的 body。
//
// 键名与取值参考 docs/projection-protocol.md §5.4 与 §5.4.1。iOS
// VehicleClientInfo 解析时**强制要求** HUID 存在，缺失会直接拒绝该帧，
// 所以 HUID 不能是 omitempty。
type ClientInfo struct {
	HUID   string `json:"HUID"`
	UUID   string `json:"uuid,omitempty"`
	HUName string `json:"HUName,omitempty"`

	PXCVersion string `json:"pxcVersion,omitempty"`
	SDKVersion string `json:"sdkVersion,omitempty"`
	Package    string `json:"package,omitempty"`
	Channel    string `json:"channel,omitempty"`
	Flavor     int    `json:"flavor,omitempty"`

	CarBrand    string `json:"carBrand,omitempty"`
	CarModel    string `json:"carModel,omitempty"`
	ProductType string `json:"productType,omitempty"`

	TransportType  int `json:"transportType,omitempty"`
	SupportConnect int `json:"supportConnect,omitempty"`
	// supportFunction 的 bit30 是 iOS sendMirrorControl 的门控位（§5.2.1）。
	SupportFunction   int `json:"supportFunction,omitempty"`
	SupportFunctionEx int `json:"supportFunctionEx,omitempty"`

	SupportScreenMirroring bool `json:"supportScreenMirroring"`
	SupportScreenTouch     bool `json:"supportScreenTouch"`
	SupportWifiQRConnect   bool `json:"supportWifiQRConnect,omitempty"`
	SupportRVHeartBeat     bool `json:"supportRVHeartBeat,omitempty"`
	SupportH264IFrame      bool `json:"supportH264IFrame,omitempty"`

	MirrorMode int `json:"mirrorMode,omitempty"`
	ScreenType int `json:"screenType,omitempty"`
	DPI        int `json:"dpi,omitempty"`

	CurrentHUTime int64 `json:"currentHUTime,omitempty"`
}

// ClientInfoReply 是手机→车 0x10011 的 body（§5.4.1 Android reply() 固定键）。
type ClientInfoReply struct {
	PXCVersion        string `json:"pxcVersion"`
	PhoneUUID         string `json:"phoneUUID"`
	PhoneBrand        string `json:"phoneBrand"`
	PhoneModel        string `json:"phoneModel"`
	PhoneOS           string `json:"phoneOs"`
	PhoneOSVersion    string `json:"phoneOsVersion"`
	Package           string `json:"package"`
	VersionCode       int    `json:"versionCode"`
	Token             uint32 `json:"token"`
	PubKey            string `json:"pubkey"`
	EncryptedHUID     string `json:"encryptedHUID"`
	SupportH264IFrame bool   `json:"supportH264IFrame"`
	SupportFunction   int    `json:"supportFunction,omitempty"`
	SupportConnect    int    `json:"supportConnect,omitempty"`
	RVPath            string `json:"rvPath,omitempty"`
}

// ConfigExtend 是 REQ_CONFIGCAPTUREEXTEND(96) / 应答(97) 的 JSON。
type ConfigExtend struct {
	ViewAreaConfig *ViewAreaConfig `json:"viewAreaConfig,omitempty"`
}

// ViewAreaConfig 是 configExtend 里的可视区域配置。
type ViewAreaConfig struct {
	State int `json:"state"`
}
