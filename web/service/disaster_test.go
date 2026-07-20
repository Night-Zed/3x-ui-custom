package service

import (
	"reflect"
	"strings"
	"testing"
)

func disasterTestRoot() map[string]any {
	return map[string]any{
		"outbounds": []any{
			map[string]any{"tag": "fallback", "protocol": "shadowsocks"},
			map[string]any{"tag": "primary-a", "protocol": "shadowsocks"},
			map[string]any{"tag": "primary-b", "protocol": "shadowsocks"},
		},
		"routing": map[string]any{"rules": []any{
			map[string]any{"outboundTag": "api"},
			map[string]any{"outboundTag": "blocked"},
			map[string]any{"outboundTag": "blocked"},
			map[string]any{"outboundTag": "primary-a"},
			map[string]any{"outboundTag": "primary-b"},
		}},
	}
}

func TestSwitchRulesInRootSwitchesOnlyFailedOutbound(t *testing.T) {
	root := disasterTestRoot()
	original, changed := switchRulesInRoot(root, []int{3, 4}, "primary-a", "fallback")
	if !changed {
		t.Fatal("expected failed outbound rule to switch")
	}
	want := map[string]string{"3": "primary-a"}
	if !reflect.DeepEqual(original, want) {
		t.Fatalf("original = %#v, want %#v", original, want)
	}
	rules := root["routing"].(map[string]any)["rules"].([]any)
	if got := rules[3].(map[string]any)["outboundTag"]; got != "fallback" {
		t.Fatalf("failed route outbound = %v, want fallback", got)
	}
	if got := rules[4].(map[string]any)["outboundTag"]; got != "primary-b" {
		t.Fatalf("healthy route outbound = %v, want primary-b", got)
	}
}

func TestRestoreDisasterTagInRootRestoresOnlyRecoveredOutbound(t *testing.T) {
	root := disasterTestRoot()
	rules := root["routing"].(map[string]any)["rules"].([]any)
	rules[3].(map[string]any)["outboundTag"] = "fallback"
	rules[4].(map[string]any)["outboundTag"] = "fallback"
	original := map[string]string{"3": "primary-a", "4": "primary-b"}
	restored := restoreDisasterTagInRoot(root, original, "primary-a", "fallback")
	if !reflect.DeepEqual(restored, map[string]string{"3": "primary-a"}) {
		t.Fatalf("restored = %#v", restored)
	}
	if got := rules[3].(map[string]any)["outboundTag"]; got != "primary-a" {
		t.Fatalf("recovered route outbound = %v, want primary-a", got)
	}
	if got := rules[4].(map[string]any)["outboundTag"]; got != "fallback" {
		t.Fatalf("failed route outbound = %v, want fallback", got)
	}
}

func TestValidateDisasterModeRejectsUnsavedOutbound(t *testing.T) {
	cfg := defaultDisasterConfig()
	cfg.Node = map[string]any{"tag": "fallback"}
	cfg.Auto.RuleIndexes = []int{3}
	cfg.Auto.OutboundTags = []string{"not-saved"}
	err := validateDisasterMode(disasterTestRoot(), cfg, "auto")
	if err == nil || !strings.Contains(err.Error(), "尚未保存") {
		t.Fatalf("error = %v, want unsaved outbound error", err)
	}
}

func TestValidateDisasterModeRequiresOneRoutePerMonitoredOutbound(t *testing.T) {
	cfg := defaultDisasterConfig()
	cfg.Node = map[string]any{"tag": "fallback"}
	cfg.Auto.RuleIndexes = []int{3}
	cfg.Auto.OutboundTags = []string{"primary-a", "primary-b"}
	err := validateDisasterMode(disasterTestRoot(), cfg, "auto")
	if err == nil || !strings.Contains(err.Error(), "没有对应") {
		t.Fatalf("error = %v, want missing route mapping error", err)
	}
}
