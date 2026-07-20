package service

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
)

const disasterSettingKey = "disasterSwitch"

// DisasterConfig is panel-owned state. The fallback outbound itself is kept in
// the Xray template so Xray can route to it, but it is hidden from the normal
// outbound editor by its tag being returned here.
type DisasterConfig struct {
	Node    map[string]any   `json:"node,omitempty"`
	Manual  DisasterManual   `json:"manual"`
	Auto    DisasterAuto     `json:"auto"`
	Records []DisasterRecord `json:"records"`
}
type DisasterManual struct {
	Enabled     bool              `json:"enabled"`
	RuleIndexes []int             `json:"ruleIndexes"`
	Original    map[string]string `json:"original"`
}
type DisasterAuto struct {
	Enabled      bool              `json:"enabled"`
	RuleIndexes  []int             `json:"ruleIndexes"`
	OutboundTags []string          `json:"outboundTags"`
	Interval     int               `json:"interval"`
	Original     map[string]string `json:"original"`
	Failures     map[string]int    `json:"failures"`
	Successes    map[string]int    `json:"successes"`
	LastError    string            `json:"lastError,omitempty"`
}
type DisasterRecord struct {
	Time     int64  `json:"time"`
	Rule     int    `json:"rule"`
	Original string `json:"original"`
	Fallback string `json:"fallback"`
	Event    string `json:"event"`
	Result   string `json:"result"`
}

var disasterMu sync.Mutex

func (s *SettingService) GetDisasterConfig() (DisasterConfig, error) {
	value, err := s.getString(disasterSettingKey)
	if err != nil || value == "" {
		return defaultDisasterConfig(), nil
	}
	var cfg DisasterConfig
	if err := json.Unmarshal([]byte(value), &cfg); err != nil {
		return DisasterConfig{}, err
	}
	normalizeDisaster(&cfg)
	return cfg, nil
}

func defaultDisasterConfig() DisasterConfig {
	return DisasterConfig{Manual: DisasterManual{Original: map[string]string{}}, Auto: DisasterAuto{Interval: 30, Original: map[string]string{}, Failures: map[string]int{}, Successes: map[string]int{}}, Records: []DisasterRecord{}}
}
func normalizeDisaster(c *DisasterConfig) {
	if c.Manual.Original == nil {
		c.Manual.Original = map[string]string{}
	}
	if c.Auto.Original == nil {
		c.Auto.Original = map[string]string{}
	}
	if c.Auto.Failures == nil {
		c.Auto.Failures = map[string]int{}
	}
	if c.Auto.Successes == nil {
		c.Auto.Successes = map[string]int{}
	}
	if c.Auto.Interval < 1 {
		c.Auto.Interval = 30
	}
	if c.Records == nil {
		c.Records = []DisasterRecord{}
	}
}
func (s *SettingService) saveDisasterConfig(c DisasterConfig) error {
	normalizeDisaster(&c)
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.saveSetting(disasterSettingKey, string(raw))
}

// DisasterService owns template mutations so a switch and its persisted state
// cannot race each other or a simultaneous cron probe.
type DisasterService struct {
	SettingService
	XraySettingService
	XrayService
	OutboundService
}

func (s *DisasterService) Get() (DisasterConfig, error) {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	return s.GetDisasterConfig()
}

// MigrateLegacyNode removes the duplicate outbound created by the first
// disaster-node implementation. The current implementation only references an
// existing outbound and never copies it into the Xray template.
func (s *DisasterService) MigrateLegacyNode() error {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	cfg, err := s.GetDisasterConfig()
	if err != nil || cfg.Node == nil {
		return err
	}
	tag := cfg.NodeTag()
	root, err := s.templateRoot()
	if err != nil {
		return err
	}
	outs, _ := root["outbounds"].([]any)
	matching := 0
	for _, out := range outs {
		if item, ok := out.(map[string]any); ok && item["tag"] == tag {
			matching++
		}
	}
	if matching < 2 {
		return nil
	}
	remove := -1
	for i := len(outs) - 1; i >= 0; i-- {
		if item, ok := outs[i].(map[string]any); ok && item["tag"] == tag && reflect.DeepEqual(item, cfg.Node) {
			remove = i
			break
		}
	}
	if remove < 0 {
		return nil
	}
	outs = append(outs[:remove], outs[remove+1:]...)
	root["outbounds"] = outs
	for _, out := range outs {
		if item, ok := out.(map[string]any); ok && item["tag"] == tag {
			cfg.Node = item
			break
		}
	}
	if err := s.saveTemplateRoot(root); err != nil {
		return err
	}
	return s.saveDisasterConfig(cfg)
}

func (s *DisasterService) SaveNode(node map[string]any) error {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	cfg, err := s.GetDisasterConfig()
	if err != nil {
		return err
	}
	if cfg.Manual.Enabled || cfg.Auto.Enabled {
		return fmt.Errorf("disable the active disaster mode before changing the fallback node")
	}
	if node["protocol"] != "shadowsocks" {
		return fmt.Errorf("fallback node only supports shadowsocks")
	}
	tag, _ := node["tag"].(string)
	if tag == "" {
		return fmt.Errorf("fallback node tag is required")
	}
	root, err := s.templateRoot()
	if err != nil {
		return err
	}
	found := false
	for _, out := range root["outbounds"].([]any) {
		if current, ok := out.(map[string]any); ok && current["tag"] == tag && current["protocol"] == "shadowsocks" {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("selected fallback outbound no longer exists")
	}
	cfg.Node = node
	return s.saveDisasterConfig(cfg)
}

func (s *DisasterService) SaveMode(kind string, rules []int, tags []string, interval int) error {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	cfg, err := s.GetDisasterConfig()
	if err != nil {
		return err
	}
	if cfg.Node == nil {
		return fmt.Errorf("configure a fallback Shadowsocks node first")
	}
	if kind == "manual" {
		if cfg.Manual.Enabled {
			return fmt.Errorf("请先关闭手动容灾模式")
		}
		cfg.Manual.RuleIndexes = uniqueDisasterInts(rules)
	} else if kind == "auto" {
		if cfg.Auto.Enabled {
			return fmt.Errorf("请先关闭自动容灾模式")
		}
		cfg.Auto.RuleIndexes = uniqueDisasterInts(rules)
		filtered := make([]string, 0, len(tags))
		for _, tag := range tags {
			if tag != "direct" && tag != "blocked" && tag != cfg.NodeTag() {
				filtered = append(filtered, tag)
			}
		}
		cfg.Auto.OutboundTags = uniqueDisasterStrings(filtered)
		if interval > 0 {
			cfg.Auto.Interval = interval
		}
		cfg.Auto.Failures = map[string]int{}
		cfg.Auto.Successes = map[string]int{}
		cfg.Auto.LastError = ""
	} else {
		return fmt.Errorf("unknown disaster mode")
	}
	root, err := s.templateRoot()
	if err != nil {
		return err
	}
	if err := validateDisasterMode(root, cfg, kind); err != nil {
		return err
	}
	return s.saveDisasterConfig(cfg)
}

func (s *DisasterService) SetEnabled(kind string, enabled bool) error {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	cfg, err := s.GetDisasterConfig()
	if err != nil {
		return err
	}
	if cfg.Node == nil {
		return fmt.Errorf("configure a fallback Shadowsocks node first")
	}
	if kind == "manual" {
		if enabled && cfg.Auto.Enabled {
			return fmt.Errorf("disable automatic disaster switching first")
		}
		if enabled {
			root, loadErr := s.templateRoot()
			if loadErr != nil {
				return loadErr
			}
			if validateErr := validateDisasterMode(root, cfg, kind); validateErr != nil {
				return validateErr
			}
			cfg.Manual.Original, err = s.switchRules(cfg.Manual.RuleIndexes, cfg.NodeTag())
			cfg.Manual.Enabled = err == nil
		} else {
			err = s.restoreRules(cfg.Manual.Original)
			cfg.Manual.Enabled = false
			cfg.Manual.Original = map[string]string{}
		}
	} else if kind == "auto" {
		if enabled && cfg.Manual.Enabled {
			return fmt.Errorf("disable manual disaster switching first")
		}
		if enabled {
			root, loadErr := s.templateRoot()
			if loadErr != nil {
				return loadErr
			}
			if validateErr := validateDisasterMode(root, cfg, kind); validateErr != nil {
				return validateErr
			}
		}
		cfg.Auto.Enabled = enabled
		cfg.Auto.Failures = map[string]int{}
		cfg.Auto.Successes = map[string]int{}
		cfg.Auto.LastError = ""
		if !enabled {
			err = s.restoreRules(cfg.Auto.Original)
			if err == nil {
				for key, originalTag := range cfg.Auto.Original {
					s.record(&cfg, key, originalTag, cfg.NodeTag(), "切回", "关闭自动容灾模式")
				}
			}
			cfg.Auto.Original = map[string]string{}
		}
	} else {
		return fmt.Errorf("unknown disaster mode")
	}
	if err != nil {
		return err
	}
	if err = s.saveDisasterConfig(cfg); err != nil {
		return err
	}
	return s.XrayService.RestartXray(true)
}

func (s *DisasterService) Tick() {
	disasterMu.Lock()
	defer disasterMu.Unlock()
	cfg, err := s.GetDisasterConfig()
	if err != nil || !cfg.Auto.Enabled || len(cfg.Auto.OutboundTags) == 0 {
		return
	}
	last, _ := s.getString("disasterLastProbe")
	if n, e := time.Parse(time.RFC3339Nano, last); e == nil && time.Since(n) < time.Duration(cfg.Auto.Interval)*time.Second {
		return
	}
	_ = s.setString("disasterLastProbe", time.Now().Format(time.RFC3339Nano))
	root, err := s.templateRoot()
	if err != nil {
		return
	}
	outs, _ := root["outbounds"].([]any)
	all, _ := json.Marshal(outs)
	testURL, _ := s.GetXrayOutboundTestUrl()
	changed := false
	type probeResult struct {
		tag    string
		ok     bool
		detail string
	}
	results := make(chan probeResult, len(cfg.Auto.OutboundTags))
	for _, outboundTag := range cfg.Auto.OutboundTags {
		go func(tag string) {
			var outbound any
			for _, v := range outs {
				if m, ok := v.(map[string]any); ok && m["tag"] == tag {
					outbound = v
					break
				}
			}
			if outbound == nil {
				results <- probeResult{tag: tag, detail: "出站不存在或尚未保存"}
				return
			}
			raw, _ := json.Marshal(outbound)
			result, testErr := s.OutboundService.TestOutbound(string(raw), testURL, string(all), "http")
			probe := probeResult{tag: tag}
			if testErr != nil {
				probe.detail = testErr.Error()
			} else if result == nil {
				probe.detail = "HTTP 检测无返回结果"
			} else {
				probe.ok = result.Success && result.StatusCode == 200
				if !probe.ok {
					probe.detail = result.Error
					if probe.detail == "" {
						probe.detail = fmt.Sprintf("HTTP 状态码 %d", result.StatusCode)
					}
				}
			}
			results <- probe
		}(outboundTag)
	}
	probeDetails := map[string]string{}
	for range cfg.Auto.OutboundTags {
		probe := <-results
		tag, ok := probe.tag, probe.ok
		probeDetails[tag] = probe.detail
		if ok {
			if cfg.Auto.Successes[tag] < 3 {
				cfg.Auto.Successes[tag]++
			}
			cfg.Auto.Failures[tag] = 0
		} else {
			if cfg.Auto.Failures[tag] < 3 {
				cfg.Auto.Failures[tag]++
			}
			cfg.Auto.Successes[tag] = 0
		}
	}
	lastErrors := []string{}
	for _, tag := range cfg.Auto.OutboundTags {
		if cfg.Auto.Failures[tag] >= 3 {
			original, changedNow := switchRulesInRoot(root, cfg.Auto.RuleIndexes, tag, cfg.NodeTag())
			for key, originalTag := range original {
				cfg.Auto.Original[key] = originalTag
				s.record(&cfg, key, originalTag, cfg.NodeTag(), "切入", tag+" 连续 3 次 HTTP 检测失败")
			}
			changed = changed || changedNow
			if !changedNow && !hasDisasterOriginalTag(cfg.Auto.Original, tag) {
				lastErrors = append(lastErrors, tag+"：所选路由规则中没有对应出站")
			} else if detail := probeDetails[tag]; detail != "" {
				lastErrors = append(lastErrors, tag+"："+detail)
			}
		}
		if cfg.Auto.Successes[tag] >= 3 {
			restored := restoreDisasterTagInRoot(root, cfg.Auto.Original, tag, cfg.NodeTag())
			for key, originalTag := range restored {
				delete(cfg.Auto.Original, key)
				s.record(&cfg, key, originalTag, cfg.NodeTag(), "切回", tag+" 连续 3 次返回 HTTP 200")
			}
			changed = changed || len(restored) > 0
		}
	}
	cfg.Auto.LastError = strings.Join(lastErrors, "；")
	if changed {
		if err := s.saveTemplateRoot(root); err == nil {
			_ = s.XrayService.RestartXray(true)
		}
	}
	_ = s.saveDisasterConfig(cfg)
}

func hasDisasterOriginalTag(original map[string]string, tag string) bool {
	for _, originalTag := range original {
		if originalTag == tag {
			return true
		}
	}
	return false
}

func restoreDisasterTagInRoot(root map[string]any, original map[string]string, tag, fallback string) map[string]string {
	routing, _ := root["routing"].(map[string]any)
	rules, _ := routing["rules"].([]any)
	restored := map[string]string{}
	for key, originalTag := range original {
		if originalTag != tag {
			continue
		}
		var index int
		if _, err := fmt.Sscanf(key, "%d", &index); err != nil || index < 3 || index >= len(rules) {
			continue
		}
		rule, _ := rules[index].(map[string]any)
		current, _ := rule["outboundTag"].(string)
		if current != fallback {
			continue
		}
		rule["outboundTag"] = originalTag
		restored[key] = originalTag
	}
	return restored
}

func validateDisasterMode(root map[string]any, cfg DisasterConfig, kind string) error {
	fallback := cfg.NodeTag()
	if fallback == "" {
		return fmt.Errorf("请先选择容灾节点")
	}
	outbounds, _ := root["outbounds"].([]any)
	existing := map[string]string{}
	for _, value := range outbounds {
		if outbound, ok := value.(map[string]any); ok {
			tag, _ := outbound["tag"].(string)
			protocol, _ := outbound["protocol"].(string)
			if tag != "" {
				existing[tag] = protocol
			}
		}
	}
	if existing[fallback] != "shadowsocks" {
		return fmt.Errorf("容灾节点已不存在，请重新选择")
	}

	indexes := cfg.Manual.RuleIndexes
	monitored := map[string]bool{}
	if kind == "auto" {
		indexes = cfg.Auto.RuleIndexes
		if len(cfg.Auto.OutboundTags) == 0 {
			return fmt.Errorf("请至少选择一个监测出站")
		}
		for _, tag := range cfg.Auto.OutboundTags {
			if tag == fallback || tag == "direct" || tag == "blocked" {
				return fmt.Errorf("监测出站 %s 不可用", tag)
			}
			if _, ok := existing[tag]; !ok {
				return fmt.Errorf("监测出站 %s 尚未保存或已被删除，请先保存 Xray 设置", tag)
			}
			monitored[tag] = true
		}
	}
	if len(indexes) == 0 {
		return fmt.Errorf("请至少选择一条路由规则")
	}
	routing, _ := root["routing"].(map[string]any)
	rules, _ := routing["rules"].([]any)
	matched := map[string]int{}
	for _, index := range indexes {
		if index < 3 || index >= len(rules) {
			return fmt.Errorf("路由规则 #%d 尚未保存或已被删除，请先保存 Xray 设置", index+1)
		}
		rule, _ := rules[index].(map[string]any)
		tag, _ := rule["outboundTag"].(string)
		if tag == "" {
			return fmt.Errorf("路由规则 #%d 没有出站", index+1)
		}
		if tag == fallback {
			return fmt.Errorf("路由规则 #%d 已经使用容灾节点，请选择其他规则", index+1)
		}
		if kind == "auto" {
			if !monitored[tag] {
				return fmt.Errorf("路由规则 #%d 的出站 %s 未加入监测列表", index+1, tag)
			}
			matched[tag]++
		}
	}
	if kind == "auto" {
		for _, tag := range cfg.Auto.OutboundTags {
			if matched[tag] == 0 {
				return fmt.Errorf("监测出站 %s 没有对应的路由规则", tag)
			}
			if matched[tag] > 1 {
				return fmt.Errorf("监测出站 %s 对应了多条路由规则，请保持一对一", tag)
			}
		}
	}
	return nil
}

func (s *DisasterService) record(c *DisasterConfig, key, original, fallback, event, result string) {
	var n int
	_, _ = fmt.Sscanf(key, "%d", &n)
	record := DisasterRecord{Time: time.Now().Unix(), Rule: n + 1, Original: original, Fallback: fallback, Event: event, Result: result}
	c.Records = append([]DisasterRecord{record}, c.Records...)
	if len(c.Records) > 500 {
		c.Records = c.Records[:500]
	}
}
func (s *DisasterService) NodeTag() string { c, _ := s.GetDisasterConfig(); return c.NodeTag() }
func (c DisasterConfig) NodeTag() string {
	if c.Node == nil {
		return ""
	}
	tag, _ := c.Node["tag"].(string)
	return tag
}
func (s *DisasterService) switchRules(indexes []int, fallback string) (map[string]string, error) {
	root, err := s.templateRoot()
	if err != nil {
		return nil, err
	}
	original, changed := switchRulesInRoot(root, indexes, "", fallback)
	if changed {
		if err := s.saveTemplateRoot(root); err != nil {
			return nil, err
		}
	}
	return original, nil
}
func (s *DisasterService) restoreRules(original map[string]string) error {
	root, err := s.templateRoot()
	if err != nil {
		return err
	}
	if s.restoreRulesInRoot(root, original) {
		return s.saveTemplateRoot(root)
	}
	return nil
}
func switchRulesInRoot(root map[string]any, indexes []int, onlyTag, fallback string) (map[string]string, bool) {
	out := map[string]string{}
	routing, _ := root["routing"].(map[string]any)
	rules, _ := routing["rules"].([]any)
	for _, i := range indexes {
		if i < 3 || i >= len(rules) {
			continue
		}
		r, _ := rules[i].(map[string]any)
		tag, _ := r["outboundTag"].(string)
		if tag == "" || tag == fallback || (onlyTag != "" && tag != onlyTag) {
			continue
		}
		out[fmt.Sprint(i)] = tag
		r["outboundTag"] = fallback
	}
	return out, len(out) > 0
}
func (s *DisasterService) restoreRulesInRoot(root map[string]any, original map[string]string) bool {
	routing, _ := root["routing"].(map[string]any)
	rules, _ := routing["rules"].([]any)
	changed := false
	for key, tag := range original {
		var i int
		if _, err := fmt.Sscanf(key, "%d", &i); err != nil || i < 3 || i >= len(rules) {
			continue
		}
		if r, ok := rules[i].(map[string]any); ok {
			r["outboundTag"] = tag
			changed = true
		}
	}
	return changed
}
func (s *DisasterService) templateRoot() (map[string]any, error) {
	raw, err := s.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return nil, err
	}
	return root, nil
}
func (s *DisasterService) mutateTemplate(f func(map[string]any) error) error {
	root, err := s.templateRoot()
	if err != nil {
		return err
	}
	if err = f(root); err != nil {
		return err
	}
	return s.saveTemplateRoot(root)
}
func (s *DisasterService) saveTemplateRoot(root map[string]any) error {
	raw, err := json.Marshal(root)
	if err != nil {
		return err
	}
	return s.SaveXraySetting(string(raw))
}
func uniqueDisasterInts(v []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, n := range v {
		if n >= 3 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
func uniqueDisasterStrings(v []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range v {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
