package service

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/xray"
)

const clientIPBlocksSettingKey = "clientIPBlocks"

type ClientIPRecord struct {
	IP        string `json:"ip"`
	Timestamp int64  `json:"timestamp"`
	Blocked   bool   `json:"blocked"`
}

func clientIPBlockKey(inboundID int, email, ip string) string {
	return fmt.Sprintf("%d|%s|%s", inboundID, email, ip)
}

func getClientIPBlocks() (map[string]bool, error) {
	setting := SettingService{}
	raw, err := setting.getString(clientIPBlocksSettingKey)
	if err != nil || raw == "" {
		return map[string]bool{}, nil
	}
	blocks := map[string]bool{}
	if err := json.Unmarshal([]byte(raw), &blocks); err != nil {
		return nil, err
	}
	return blocks, nil
}

func (s *InboundService) SetClientIPBlocked(inboundID int, email, ip string, blocked bool) error {
	if net.ParseIP(ip) == nil || strings.TrimSpace(email) == "" {
		return fmt.Errorf("valid client email and IP are required")
	}
	inbound, err := s.GetInbound(inboundID)
	if err != nil {
		return err
	}
	var settings struct {
		Clients []struct {
			Email string `json:"email"`
		} `json:"clients"`
	}
	if err := json.Unmarshal([]byte(inbound.Settings), &settings); err != nil {
		return err
	}
	found := false
	for _, client := range settings.Clients {
		if client.Email == email {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("client does not belong to inbound")
	}
	blocks, err := getClientIPBlocks()
	if err != nil {
		return err
	}
	key := clientIPBlockKey(inboundID, email, ip)
	if blocked {
		blocks[key] = true
	} else {
		delete(blocks, key)
	}
	raw, err := json.Marshal(blocks)
	if err != nil {
		return err
	}
	return (&SettingService{}).saveSetting(clientIPBlocksSettingKey, string(raw))
}

func (s *InboundService) GetClientIPRecords(inboundID int, email string) ([]ClientIPRecord, error) {
	raw, err := s.GetInboundClientIps(email)
	if err != nil {
		raw = ""
	}
	records := []ClientIPRecord{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &records); err != nil {
			return nil, err
		}
	}
	blocks, err := getClientIPBlocks()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for i := range records {
		records[i].Blocked = blocks[clientIPBlockKey(inboundID, email, records[i].IP)]
		seen[records[i].IP] = true
	}
	prefix := fmt.Sprintf("%d|%s|", inboundID, email)
	for key := range blocks {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		ip := strings.TrimPrefix(key, prefix)
		if !seen[ip] {
			records = append(records, ClientIPRecord{IP: ip, Blocked: true})
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Timestamp > records[j].Timestamp })
	return records, nil
}

// ApplyClientIPBlocks injects panel-owned rules into the runtime config only.
// The stored routing template remains untouched, so rule numbering used by
// disaster switching never shifts.
func (s *InboundService) ApplyClientIPBlocks(config *xray.Config) error {
	blocks, err := getClientIPBlocks()
	if err != nil || len(blocks) == 0 {
		return err
	}
	var routing map[string]any
	if len(config.RouterConfig) > 0 {
		_ = json.Unmarshal(config.RouterConfig, &routing)
	}
	if routing == nil {
		routing = map[string]any{}
	}
	rules, _ := routing["rules"].([]any)
	injected := make([]any, 0, len(blocks)+len(rules))
	for key := range blocks {
		parts := strings.SplitN(key, "|", 3)
		if len(parts) != 3 {
			continue
		}
		var inboundID int
		if _, err := fmt.Sscanf(parts[0], "%d", &inboundID); err != nil {
			continue
		}
		inbound, err := s.GetInbound(inboundID)
		if err != nil {
			continue
		}
		injected = append(injected, map[string]any{"type": "field", "ruleTag": "3x-client-ip-block", "inboundTag": []string{inbound.Tag}, "user": []string{parts[1]}, "source": []string{parts[2]}, "outboundTag": "blocked"})
	}
	routing["rules"] = append(injected, rules...)
	raw, err := json.Marshal(routing)
	if err != nil {
		return err
	}
	config.RouterConfig = raw
	return nil
}
