package worker

import (
	"github.com/Steamauto/Steamauto-go/internal/store"
	"path/filepath"
	"testing"
	"time"
)

func TestDailyRentalStats(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.json")
	m, err := store.NewMonitorStore(path)
	if err != nil {
		t.Fatal(err)
	}
	rent := normalizePortfolioRow("出租", map[string]any{
		"commodityInfo":        map[string]any{"shortLeasePrice": float64(23)},
		"leaseExpireTimestamp": float64(1700000000000), "orderStatusDesc": "租赁中", "orderNo": "r",
	})
	free := normalizePortfolioRow("出租", map[string]any{
		"commodityInfo":   map[string]any{"shortLeasePrice": float64(900)},
		"leaseExpireTime": "租赁到期2024.01.01 16:00:00", "orderStatusDesc": "白玩中", "orderNo": "f",
	})
	if rent.Expiry != 1700000000 || free.Expiry != time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC).Unix() {
		t.Fatal("expiry conversion")
	}
	m.SaveSnapshot("a", "出租", []store.ItemRow{rent, rent, free, {Status: "归还中"}})
	m.SaveSnapshot("a", "库存", []store.ItemRow{{Money: "￥1,000.00"}, {Money: "—"}})
	prices := normalizePrices(map[string]any{"marketPriceTotal": "1,234.56", "buyPriceTotal": "1500", "profitAndLossTotal": "-265.44"}, []map[string]any{{"rentPrice": "1.23", "assetBuyPrice": "--"}})
	prices.Aggregate = true
	prices.Own = 1
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	m.RecordDaily("a", now, prices)
	m.RecordDaily("a", now.Add(time.Minute), nil)
	m.RecordDaily("a", now.Add(time.Hour), prices)
	m.SetSyncState("a", "同步完成")
	m, err = store.NewMonitorStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := m.Stats()
	if len(s.Trend) != 2 || s.Trend[1].Date != "2026-12-25" || s.Current.Rate != 23 || s.Current.Free != 1 || *s.Trend[1].Market != 123456 || *s.Prices.Cost != 150000 || *s.Prices.Change != -26544 || *s.Prices.Items[0].Rent != 123 || s.Prices.Items[0].Cost != nil || len(s.Orders) != 2 {
		t.Fatalf("%+v", s)
	}
	for _, point := range s.Trend {
		if *point.Cost != 150000 || *point.Change != -26544 || *point.Count != 1 {
			t.Fatalf("missing daily price data %+v", point)
		}
	}
	m.SetSyncState("b", "同步中")
	if m.Stats().Prices != nil || len(m.Stats().Trend) != 0 {
		t.Fatal("history crossed accounts")
	}
}

func TestAggregateCoverage(t *testing.T) {
	type row = map[string]any
	data := row{"marketPriceTotal": "40.04", "totalCount": "4", "buyPriceTotal": "60", "profitAndLossTotal": "-19.96", "profitAndLossRangeTotal": "-33.27"}
	items := []row{{"templateHashName": "A", "marketPrice": "10.01", "assetMergeCount": 4, "ownInventoryCount": 1, "rentedInventoryCount": 3, "ownInventoryList": []any{row{"assetId": "1"}}}}
	inv := []row{{"SteamAssetId": "1", "TemplateInfo": row{"ShowMarkPrice": "￥10.01"}}, {"SteamAssetId": "2", "TemplateInfo": row{"ShowMarkPrice": "--"}}}
	var orders []row
	for i, status := range []string{"租赁中", "白玩中", "归还中", "已完成"} {
		orders = append(orders, row{"orderNo": i + 1, "orderStatusDesc": status, "commodityInfo": row{"commodityHashName": "A"}})
	}
	p, err := validatedPrices(data, items, inv, orders)
	if err != nil || p.Own != 1 || p.Rented != 3 || *p.Range != -3327 || *p.Market != 4004 {
		t.Fatal(p, err)
	}
	for _, status := range []string{"客服介入", "客服仲裁", "客服仲裁中"} {
		orders[2]["orderStatusDesc"] = status
		got, err := validatedPrices(data, items, inv, orders)
		if err != nil || got.Rented != 3 {
			t.Fatalf("%s: prices=%+v err=%v", status, got, err)
		}
	}
	reject := func() {
		t.Helper()
		if _, err := validatedPrices(data, items, inv, orders); err == nil {
			t.Fatal("accepted inconsistent coverage")
		}
	}
	orders[0]["commodityInfo"] = row{"commodityHashName": "B"}
	reject()
	orders[0]["commodityInfo"] = orders[1]["commodityInfo"]
	inv[1]["TemplateInfo"] = inv[0]["TemplateInfo"]
	reject()
	inv = inv[:1]
	data["marketPriceTotal"] = "40.05"
	reject()
	data["marketPriceTotal"] = "40.04"
	items[0]["rentedInventoryCount"] = 2
	reject()
}

func TestExcludeInventoryOnlyHistory(t *testing.T) {
	m, _ := store.NewMonitorStore("")
	m.SetSyncState("a", "同步完成")
	v := int64(123)
	m.RecordDaily("a", time.Now(), &store.Prices{Market: &v})
	s := m.Stats()
	if s.Prices != nil || s.Trend[0].Market != nil {
		t.Fatal("legacy market leaked into aggregate trend")
	}
}
