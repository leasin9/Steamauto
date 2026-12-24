package uu

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// Pages count groups, while totalCount counts individual items.
func (c *Client) FetchPriceTrend(ctx context.Context, refresh bool) (map[string]any, []map[string]any, error) {
	var totals map[string]any
	var rows []map[string]any
	seen := map[string]bool{}
	for page := 1; ; page++ {
		res, err := c.CallAPICtx(ctx, http.MethodPost, "/api/youpin/commodity-agg/inventory/trend/data", map[string]any{
			"forceRefresh": refresh && page == 1, "pageIndex": page, "pageSize": 50, "queryType": 1,
		}, false, false)
		if err != nil {
			return nil, nil, err
		}
		if code := responseCode(res); code != "0" {
			return nil, nil, fmt.Errorf("涨跌查询失败 code=%s", code)
		}
		data, _ := res["data"].(map[string]any)
		pages, err := strconv.Atoi(asString(data["totalPages"]))
		last, flagErr := strconv.Atoi(asString(data["lastPageFlag"]))
		if err != nil || flagErr != nil || pages < page || pages > 1000 || (last != 0 && last != 1) || (last == 1) != (page == pages) {
			return nil, nil, errors.New("涨跌分页标记异常")
		}
		if page == 1 {
			totals = data
		} else {
			for _, key := range []string{"totalPages", "totalCount", "marketPriceTotal", "buyPriceTotal", "profitAndLossTotal"} {
				if asString(data[key]) != asString(totals[key]) {
					return nil, nil, errors.New("翻页期间涨跌汇总发生变化")
				}
			}
		}
		raw, ok := data["itemsInfos"].([]any)
		if !ok || (len(raw) == 0 && pages > 1) {
			return nil, nil, errors.New("涨跌明细缺页")
		}
		for _, v := range raw {
			row, _ := v.(map[string]any)
			key := asString(row["templateUniqueKey"])
			if key == "" || seen[key] {
				return nil, nil, errors.New("涨跌分组标识缺失或重复")
			}
			seen[key] = true
			rows = append(rows, row)
		}
		if last == 1 {
			return totals, rows, nil
		}
	}
}
