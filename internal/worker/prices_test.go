package worker

import (
	"strconv"
	"strings"
	"testing"
)

func TestTransferReconciliation(t *testing.T) {
	data := map[string]any{"totalCount": 4, "marketPriceTotal": 400}
	rows := []map[string]any{{
		"templateHashName": "AK-47", "ownInventoryCount": 0,
		"rentedInventoryCount": 4, "assetMergeCount": 4, "marketPrice": 100,
	}}
	var orders []map[string]any
	for i, status := range []string{"租赁中", "租赁中", "租赁中", "转交中"} {
		orders = append(orders, map[string]any{
			"orderNo": strconv.Itoa(i + 1), "orderStatusDesc": status,
			"commodityInfo": map[string]any{"commodityHashName": "AK-47"},
		})
	}
	p, err := validatedPrices(data, rows, nil, orders)
	if err != nil || p.Rented != 4 || !p.Aggregate {
		t.Fatalf("transfer reconciliation: prices=%+v err=%v", p, err)
	}
	// Same template split across two price groups must consume four orders.
	rows[0]["rentedInventoryCount"], rows[0]["assetMergeCount"] = 2, 2
	rows = append(rows, rows[0])
	if _, err := validatedPrices(data, rows, nil, orders); err != nil {
		t.Fatalf("split groups: %v", err)
	}
	orders[3]["orderStatusDesc"] = "已完成"
	_, err = validatedPrices(data, rows, nil, orders)
	if err == nil {
		t.Fatal("completed order counted as rented")
	}
	for _, detail := range []string{"AK-47", "订单 3", "平台 4", "已完成:1", "租赁中:3"} {
		if !strings.Contains(err.Error(), detail) {
			t.Errorf("missing %q in %v", detail, err)
		}
	}
}
