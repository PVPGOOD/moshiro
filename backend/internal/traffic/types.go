package traffic

const (
	KindAPI   = "api"
	KindPage  = "page"
	KindAsset = "asset"
)

type Option struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

type RangeOption struct {
	Code    string `json:"code"`
	Label   string `json:"label"`
	Seconds int64  `json:"seconds"`
}

type StatusBucket struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Tone  string `json:"tone"`
	Count int64  `json:"count"`
}

type TrendPoint struct {
	Ts     int64 `json:"ts"`
	Count  int64 `json:"count"`
	Errors int64 `json:"errors"`
}

type AlertItem struct {
	IP             string `json:"ip"`
	Country        string `json:"country,omitempty"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	SensitiveLabel string `json:"sensitive_label"`
	Tone           string `json:"tone"`
	Count          int64  `json:"count"`
	Errors         int64  `json:"errors"`
	LastSeen       string `json:"last_seen"`
}

type SummaryResponse struct {
	Range          string         `json:"range"`
	Day            string         `json:"day,omitempty"`
	Ranges         []RangeOption  `json:"ranges"`
	Kinds          []Option       `json:"kinds"`
	Methods        []Option       `json:"methods"`
	TotalRequests  int64          `json:"total_requests"`
	RPM            float64        `json:"rpm"`
	ErrorCount     int64          `json:"error_count"`
	ErrorRate      float64        `json:"error_rate"`
	AvgLatencyMs   float64        `json:"avg_latency_ms"`
	P95LatencyMs   int64          `json:"p95_latency_ms"`
	UniqueIPs      int64          `json:"unique_ips"`
	SensitiveCount int64          `json:"sensitive_count"`
	SensitiveHint  string         `json:"sensitive_hint"`
	TotalBytes     int64          `json:"total_bytes"`
	Statuses       []StatusBucket `json:"statuses"`
	Trend          []TrendPoint   `json:"trend"`
	Alerts         []AlertItem    `json:"alerts"`
}

type PathStat struct {
	Method         string  `json:"method"`
	Path           string  `json:"path"`
	Kind           string  `json:"kind"`
	KindLabel      string  `json:"kind_label"`
	Sensitive      bool    `json:"sensitive,omitempty"`
	SensitiveLabel string  `json:"sensitive_label,omitempty"`
	SensitiveTone  string  `json:"sensitive_tone,omitempty"`
	Count          int64   `json:"count"`
	Errors         int64   `json:"errors"`
	ErrorRate      float64 `json:"error_rate"`
	AvgMs          float64 `json:"avg_ms"`
	P95Ms          int64   `json:"p95_ms"`
	Share          float64 `json:"share"`
}

type PathsResponse struct {
	Total      int64      `json:"total"`
	GroupTotal int64      `json:"group_total"`
	Page       int        `json:"page"`
	PerPage    int        `json:"per_page"`
	HasPrev    bool       `json:"has_prev"`
	HasNext    bool       `json:"has_next"`
	Items      []PathStat `json:"items"`
}

type IPStat struct {
	IP       string `json:"ip"`
	Country  string `json:"country,omitempty"`
	Count    int64  `json:"count"`
	Errors   int64  `json:"errors"`
	LastSeen string `json:"last_seen"`
}

type UAStat struct {
	UA    string  `json:"ua"`
	Count int64   `json:"count"`
	Share float64 `json:"share"`
}

type ClientsResponse struct {
	IPs     []IPStat `json:"ips"`
	IPTotal int64    `json:"ip_total"`
	UAs     []UAStat `json:"uas"`
	UATotal int64    `json:"ua_total"`
	Page    int      `json:"page"`
	PerPage int      `json:"per_page"`
	HasPrev bool     `json:"has_prev"`
	HasNext bool     `json:"has_next"`
}

type EventLog struct {
	ID             int64  `json:"id"`
	Time           string `json:"time"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	Kind           string `json:"kind"`
	KindLabel      string `json:"kind_label"`
	Sensitive      bool   `json:"sensitive,omitempty"`
	SensitiveLabel string `json:"sensitive_label,omitempty"`
	SensitiveTone  string `json:"sensitive_tone,omitempty"`
	Status         int    `json:"status"`
	StatusTone     string `json:"status_tone"`
	LatencyMs      int64  `json:"latency_ms"`
	Bytes          int64  `json:"bytes"`
	IP             string `json:"ip"`
	Country        string `json:"country,omitempty"`
	UA             string `json:"ua,omitempty"`
	RequestID      string `json:"request_id,omitempty"`
}

type LogsResponse struct {
	Items   []EventLog `json:"items"`
	Total   int64      `json:"total"`
	Page    int        `json:"page"`
	PerPage int        `json:"per_page"`
	HasPrev bool       `json:"has_prev"`
	HasNext bool       `json:"has_next"`
}

type DayStat struct {
	Day        string `json:"day"`
	Total      int64  `json:"total"`
	Errors     int64  `json:"errors"`
	UniqueIPs  int64  `json:"unique_ips"`
	TotalBytes int64  `json:"total_bytes"`
}

type DaysResponse struct {
	Items []DayStat `json:"items"`
}

type DeleteDayResponse struct {
	Day           string `json:"day"`
	Deleted       int64  `json:"deleted"`
	RollupDeleted int64  `json:"rollup_deleted"`
}

type DeleteResult struct {
	EventsDeleted    int64 `json:"events_deleted"`
	RollupDeleted    int64 `json:"rollup_deleted"`
	DryRun           bool  `json:"dry_run"`
	RollupApplicable bool  `json:"rollup_applicable"`
}

var kindLabels = map[string]string{
	KindAPI:   "接口",
	KindPage:  "页面",
	KindAsset: "资源",
}

func KindLabel(kind string) string {
	if label, ok := kindLabels[kind]; ok {
		return label
	}
	return kind
}

func StatusTone(status int) string {
	switch {
	case status >= 500:
		return "danger"
	case status >= 400:
		return "warning"
	case status >= 300:
		return "info"
	default:
		return "success"
	}
}

func KindOptions() []Option {
	return []Option{
		{Code: "", Label: "全部"},
		{Code: KindAPI, Label: kindLabels[KindAPI]},
		{Code: KindPage, Label: kindLabels[KindPage]},
		{Code: KindAsset, Label: kindLabels[KindAsset]},
	}
}

func MethodOptions() []Option {
	return []Option{
		{Code: "", Label: "全部方法"},
		{Code: "GET", Label: "GET"},
		{Code: "POST", Label: "POST"},
		{Code: "PUT", Label: "PUT"},
		{Code: "PATCH", Label: "PATCH"},
		{Code: "DELETE", Label: "DELETE"},
		{Code: "HEAD", Label: "HEAD"},
	}
}

func RangeOptions() []RangeOption {
	return []RangeOption{
		{Code: "1h", Label: "1 小时", Seconds: 3600},
		{Code: "24h", Label: "24 小时", Seconds: 86400},
		{Code: "7d", Label: "7 天", Seconds: 7 * 86400},
		{Code: "30d", Label: "30 天", Seconds: 30 * 86400},
	}
}

// SensitiveRule defines a single-source sensitive endpoint registered by the router.
type SensitiveRule struct {
	Method string
	Path   string
	Label  string
	Tone   string
}

func resolveRange(code string) RangeOption {
	for _, r := range RangeOptions() {
		if r.Code == code {
			return r
		}
	}
	return RangeOptions()[1]
}
