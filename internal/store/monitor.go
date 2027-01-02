package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type ItemRow struct {
	DailyCents *int64 `json:"daily_cents,omitempty"`
	Expiry     int64  `json:"expiry,omitempty"`
	Asset      string `json:"asset,omitempty"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Note       string `json:"note"`
	Money      string `json:"money"`
	Number     string `json:"number,omitempty"`
	Stamp      int64  `json:"stamp,omitempty"`
}

type EventRow struct {
	Stamp    int64  `json:"stamp"`
	Message  string `json:"message"`
	Interval int    `json:"interval"`
}

type OfferRow struct {
	Stamp  int64  `json:"stamp"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Offer  string `json:"offer"`
	Result string `json:"result"`
}

type MonitorData struct {
	Prices      map[string]*Prices            `json:"prices,omitempty"`
	Daily       map[string]map[string]Point   `json:"daily,omitempty"`
	Account     string                        `json:"account"`
	SyncStamp   int64                         `json:"sync_stamp"`
	SyncMessage string                        `json:"sync_message"`
	Snapshots   map[string][]ItemRow          `json:"snapshots"`
	History     map[string]map[string]ItemRow `json:"history"`
	Offers      []OfferRow                    `json:"offers"`
	Events      []EventRow                    `json:"events"`
}

type MonitorStore struct {
	mu   sync.RWMutex
	path string
	data MonitorData
}

func NewMonitorStore(path string) (*MonitorStore, error) {
	s := &MonitorStore{
		path: path,
		data: MonitorData{
			SyncMessage: "等待首次同步",
			Snapshots:   make(map[string][]ItemRow),
			History:     map[string]map[string]ItemRow{"出租": {}, "出售": {}},
			Offers:      []OfferRow{},
			Events:      []EventRow{},
		},
	}
	if err := s.load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return s, nil
}

func (s *MonitorStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var d MonitorData
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	if d.Snapshots == nil {
		d.Snapshots = make(map[string][]ItemRow)
	}
	if d.History == nil {
		d.History = map[string]map[string]ItemRow{"出租": {}, "出售": {}}
	}
	if d.History["出租"] == nil {
		d.History["出租"] = map[string]ItemRow{}
	}
	if d.History["出售"] == nil {
		d.History["出售"] = map[string]ItemRow{}
	}
	s.data = d
	return nil
}

func (s *MonitorStore) saveLocked() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o700)
	raw, err := json.Marshal(s.data)
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func (s *MonitorStore) SetSyncState(account, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account != "" {
		s.data.Account = account
	}
	s.data.SyncStamp = time.Now().Unix()
	s.data.SyncMessage = msg
	s.saveLocked()
}

func (s *MonitorStore) SaveSnapshot(account, kind string, rows []ItemRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account != "" {
		s.data.Account = account
	}
	s.data.Snapshots[kind] = rows
	if kind == "出租" || kind == "出售" {
		if s.data.History[kind] == nil {
			s.data.History[kind] = make(map[string]ItemRow)
		}
		now := time.Now().Unix()
		for _, r := range rows {
			if r.Number != "" {
				r.Stamp = now
				s.data.History[kind][r.Number] = r
			}
		}
	}
	s.saveLocked()
}

func (s *MonitorStore) RecordEvent(account, message string, interval int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account != "" {
		s.data.Account = account
	}
	s.data.Events = append(s.data.Events, EventRow{
		Stamp:    time.Now().Unix(),
		Message:  message,
		Interval: interval,
	})
	if len(s.data.Events) > 200 {
		s.data.Events = s.data.Events[len(s.data.Events)-200:]
	}
	s.saveLocked()
}

func (s *MonitorStore) RecordOffer(account, orderID, name, offerID, result string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account != "" {
		s.data.Account = account
	}
	row := OfferRow{
		Stamp:  time.Now().Unix(),
		ID:     orderID,
		Name:   name,
		Offer:  offerID,
		Result: result,
	}
	replaced := false
	for i := range s.data.Offers {
		if s.data.Offers[i].ID == orderID && s.data.Offers[i].Offer == offerID {
			s.data.Offers[i] = row
			replaced = true
			break
		}
	}
	if !replaced {
		s.data.Offers = append(s.data.Offers, row)
	}
	if len(s.data.Offers) > 200 {
		s.data.Offers = s.data.Offers[len(s.data.Offers)-200:]
	}
	s.saveLocked()
}

type PortfolioCounts struct {
	Cooling int `json:"cooling"`
	Pending int `json:"pending"`
	Listed  int `json:"listed"`
	Rented  int `json:"rented"`
}

type DashboardSummary struct {
	SyncStamp   int64            `json:"sync_stamp"`
	SyncMessage string           `json:"sync_message"`
	Counts      *PortfolioCounts `json:"counts"`
}

// CountsAsRented includes pending transfers, returns and disputes for asset counts only.
func CountsAsRented(status string) bool {
	switch status {
	case "租赁中", "白玩中", "出租中", "转交中", "归还中", "客服介入", "客服仲裁", "客服仲裁中", "仲裁中":
		return true
	}
	return false
}

// Summary uses current snapshots only, without copying or sorting order history.
func (s *MonitorStore) Summary() DashboardSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := DashboardSummary{SyncStamp: s.data.SyncStamp, SyncMessage: s.data.SyncMessage}
	snaps := s.data.Snapshots
	if len(snaps) == 0 {
		return result
	}

	// Claim assets in priority order. Identical names can be distinct items.
	seen := make(map[string]bool)
	claim := func(row ItemRow) bool {
		if row.Asset == "" || row.Asset == "0" {
			return true
		}
		if seen[row.Asset] {
			return false
		}
		seen[row.Asset] = true
		return true
	}
	var counts PortfolioCounts
	for _, row := range snaps["出租"] {
		if CountsAsRented(row.Status) && claim(row) {
			counts.Rented++
		}
	}
	for _, kind := range []string{"待租", "零CD"} {
		for _, row := range snaps[kind] {
			if claim(row) {
				counts.Listed++
			}
		}
	}
	// Sale-only listings are unavailable for lease.
	for _, row := range snaps["在售"] {
		claim(row)
	}
	for _, row := range snaps["库存"] {
		if !claim(row) {
			continue
		}
		switch row.Status {
		case "暂不可交易":
			counts.Cooling++
		case "可交易":
			counts.Pending++
		}
	}
	result.Counts = &counts
	return result
}

type DashboardSnapshot struct {
	Account     string               `json:"account"`
	SyncStamp   int64                `json:"sync_stamp"`
	SyncMessage string               `json:"sync_message"`
	Snapshots   map[string][]ItemRow `json:"snapshots"`
	HistoryRent []ItemRow            `json:"history_rent"`
	HistorySale []ItemRow            `json:"history_sale"`
	Offers      []OfferRow           `json:"offers"`
	Events      []EventRow           `json:"events"`
}

func (s *MonitorStore) Snapshot() DashboardSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snaps := make(map[string][]ItemRow, len(s.data.Snapshots))
	for k, v := range s.data.Snapshots {
		cp := make([]ItemRow, len(v))
		copy(cp, v)
		snaps[k] = cp
	}

	rent := make([]ItemRow, 0, len(s.data.History["出租"]))
	for _, r := range s.data.History["出租"] {
		rent = append(rent, r)
	}
	sort.Slice(rent, func(i, j int) bool { return rent[i].Stamp > rent[j].Stamp })

	sale := make([]ItemRow, 0, len(s.data.History["出售"]))
	for _, r := range s.data.History["出售"] {
		sale = append(sale, r)
	}
	sort.Slice(sale, func(i, j int) bool { return sale[i].Note > sale[j].Note })

	offers := make([]OfferRow, len(s.data.Offers))
	copy(offers, s.data.Offers)
	sort.Slice(offers, func(i, j int) bool { return offers[i].Stamp > offers[j].Stamp })

	events := make([]EventRow, len(s.data.Events))
	copy(events, s.data.Events)
	sort.Slice(events, func(i, j int) bool { return events[i].Stamp > events[j].Stamp })
	if len(events) > 20 {
		events = events[:20]
	}

	return DashboardSnapshot{
		Account:     s.data.Account,
		SyncStamp:   s.data.SyncStamp,
		SyncMessage: s.data.SyncMessage,
		Snapshots:   snaps,
		HistoryRent: rent,
		HistorySale: sale,
		Offers:      offers,
		Events:      events,
	}
}
