package store

import (
	"sort"
	"time"
)

type PriceItem struct {
	Own, Rented                int
	Name                       string
	Market, Cost, Change, Rent *int64
}

type Prices struct {
	Aggregate            bool
	Own, Rented          int
	Range                *int64 // percentage in hundredths
	Market, Cost, Change *int64
	Items                []PriceItem
}

type Point struct {
	Aggregate            bool
	Date                 string
	Rate                 int64
	Leases, Quoted, Free int
	Market, Cost, Change *int64
	Count                *int
}

type Stats struct {
	Prices        *Prices
	Current       Point
	Trend         []Point
	Orders, Sales []ItemRow
	Stamp         int64
	Message       string
}

func summarize(snaps map[string][]ItemRow) (Point, []ItemRow) {
	var p Point
	var orders []ItemRow
	seen := map[string]bool{}
	for _, r := range snaps["出租"] {
		if r.Number != "" && seen[r.Number] {
			continue
		}
		seen[r.Number] = true
		switch r.Status {
		case "白玩中":
			p.Free++
		case "租赁中", "出租中":
			p.Leases++
			if r.DailyCents != nil {
				p.Rate += *r.DailyCents
				p.Quoted++
			}
		default:
			continue
		}
		orders = append(orders, r)
	}
	return p, orders
}

// Keep the last complete observation per Shanghai calendar day and account.
func (s *MonitorStore) RecordDaily(account string, now time.Time, prices *Prices) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account == "" || s.data.Account != account {
		return
	}
	p, _ := summarize(s.data.Snapshots)
	p.Date = now.In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	if s.data.Daily == nil {
		s.data.Daily = make(map[string]map[string]Point)
	}
	if s.data.Daily[account] == nil {
		s.data.Daily[account] = make(map[string]Point)
	}
	if s.data.Prices == nil {
		s.data.Prices = make(map[string]*Prices)
	}
	s.data.Prices[account] = prices
	if prices != nil {
		p.Market, p.Cost, p.Change = prices.Market, prices.Cost, prices.Change
		p.Aggregate = prices.Aggregate
		count := prices.Own + prices.Rented
		p.Count = &count
	} else {
		previous := s.data.Daily[account][p.Date]
		p.Aggregate = previous.Aggregate
		p.Market, p.Cost, p.Change, p.Count = previous.Market, previous.Cost, previous.Change, previous.Count
	}
	s.data.Daily[account][p.Date] = p
	// Persisted together with the sync completion state.
}

func (s *MonitorStore) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := &s.data
	out := Stats{Prices: d.Prices[d.Account], Stamp: d.SyncStamp, Message: d.SyncMessage}
	if out.Prices != nil && !out.Prices.Aggregate {
		out.Prices = nil
	}
	out.Current, out.Orders = summarize(d.Snapshots)
	for _, p := range d.Daily[d.Account] {
		if !p.Aggregate {
			p.Market, p.Change, p.Cost, p.Count = nil, nil, nil, nil
		}
		out.Trend = append(out.Trend, p)
	}
	sort.Slice(out.Trend, func(i, j int) bool { return out.Trend[i].Date < out.Trend[j].Date })
	for _, r := range d.Snapshots["出售"] {
		if r.Status == "已完成" {
			out.Sales = append(out.Sales, r)
		}
	}
	return out
}
