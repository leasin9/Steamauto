package worker

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/store"
	"github.com/Steamauto/Steamauto-go/internal/uu"
)

func (m *Manager) runMonitorSync(ctx context.Context) {
	cfg := m.cfgStore.Get().MonitorSync
	interval := time.Duration(cfg.Interval) * time.Second
	m.log.Info("MonitorSync", "悠悠有品监控看板同步任务已启动，间隔 %d 秒", cfg.Interval)

	for {
		if err := m.SyncPortfolioCtx(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			m.updateState("monitor_sync", true, err.Error())
			if errors.Is(err, uu.ErrLoginExpired) {
				return
			}
		} else {
			m.updateState("monitor_sync", true, "")
		}
		if !sleepCtx(ctx, interval) {
			return
		}
	}
}

// SyncPortfolioNow performs an immediate read-only UU portfolio sync.
func (m *Manager) SyncPortfolioNow() error {
	return m.syncPortfolio(context.Background(), true)
}

// SyncPortfolioCtx performs a cancellable read-only UU portfolio sync.
func (m *Manager) SyncPortfolioCtx(ctx context.Context) error {
	return m.syncPortfolio(ctx, false)
}

func (m *Manager) syncPortfolio(ctx context.Context, refresh bool) error {
	var inventory, rentals []map[string]any
	st := m.uu.Status()
	if !st.LoggedIn {
		return errors.New("悠悠有品未登录")
	}
	m.monitor.SetSyncState(st.UserID, "同步中")
	opID := m.log.Begin("MonitorSync", "同步悠悠有品看板数据")
	var failed []string
	var summary []string
	for _, kind := range uu.PortfolioKinds() {
		if ctx.Err() != nil {
			m.log.End(opID, logger.LevelWarn, "同步已取消")
			return ctx.Err()
		}
		rawRows, err := m.uu.FetchPortfolioRowsCtx(ctx, kind)
		if err != nil {
			failed = append(failed, kind)
			if errors.Is(err, uu.ErrLoginExpired) {
				m.monitor.SetSyncState(st.UserID, "悠悠登录已失效")
				m.log.End(opID, logger.LevelError, "悠悠登录已失效")
				return err
			}
			continue
		}
		switch kind {
		case "库存":
			inventory = rawRows
		case "出租":
			rentals = rawRows
		}
		rows := make([]store.ItemRow, 0, len(rawRows))
		for _, r := range rawRows {
			rows = append(rows, normalizePortfolioRow(kind, r))
		}
		m.monitor.SaveSnapshot(st.UserID, kind, rows)
		summary = append(summary, fmt.Sprintf("%s %d", kind, len(rows)))
		if !sleepCtx(ctx, 300*time.Millisecond) {
			m.log.End(opID, logger.LevelWarn, "同步已取消")
			return ctx.Err()
		}
	}
	if len(failed) > 0 {
		msg := "部分失败：" + strings.Join(failed, "、")
		m.monitor.SetSyncState(st.UserID, msg)
		m.log.End(opID, logger.LevelWarn, "%s（已同步：%s）", msg, strings.Join(summary, " / "))
		return errors.New(msg)
	}
	var prices *store.Prices
	data, items, err := m.uu.FetchPriceTrend(ctx, refresh)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		prices, err = validatedPrices(data, items, inventory, rentals)
	}
	m.monitor.RecordDaily(st.UserID, time.Now(), prices)
	if err != nil {
		m.monitor.SetSyncState(st.UserID, "涨跌未通过核对，暂不更新市价")
		m.log.End(opID, logger.LevelWarn, "涨跌同步失败: %v", err)
		return err
	}
	m.monitor.SetSyncState(st.UserID, "同步完成")
	m.log.End(opID, logger.LevelInfo, "同步完成：%s", strings.Join(summary, " / "))
	return nil
}

func normalizePortfolioRow(kind string, row map[string]any) store.ItemRow {
	var name, status, note, money, asset string
	var daily *int64
	var expiry int64
	status = kind

	switch kind {
	case "库存":
		asset = strVal(row["SteamAssetId"])
		tpl, _ := row["TemplateInfo"].(map[string]any)
		name = strVal(tpl["CommodityName"])
		if tradable, _ := row["Tradable"].(bool); !tradable {
			status = "暂不可交易"
		} else if toFloat(row["AssetStatus"]) != 0 {
			status = "已占用"
		} else {
			status = "可交易"
		}
		money = strVal(tpl["ShowMarkPrice"])
		if ai, _ := row["AssetInfo"].(map[string]any); ai != nil {
			if wear := strVal(ai["AbradeStr"]); wear != "" {
				note = "磨损 " + wear
			}
		}
	case "出租":
		ci, _ := row["commodityInfo"].(map[string]any)
		asset = firstNonEmpty(strVal(ci["steamAssetId"]), strVal(row["steamAssetId"]))
		name = strVal(ci["name"])
		status = firstNonEmpty(strVal(row["orderStatusDesc"]), "待核实")
		note = strVal(row["leaseDaysDesc"])
		money = strVal(row["leaseAmountDesc"])
		if cents, err := strconv.ParseInt(strVal(ci["shortLeasePrice"]), 10, 64); err == nil && cents >= 0 {
			daily = &cents
		}
		expiry, _ = strconv.ParseInt(strVal(row["leaseExpireTimestamp"]), 10, 64)
		if expiry > 1e12 {
			expiry /= 1000
		}
		if expiry < 1e9 || expiry > 1e10 {
			expiry = 0
			if t, err := time.ParseInLocation("2006.01.02 15:04:05", strings.TrimPrefix(strVal(row["leaseExpireTime"]), "租赁到期"), time.FixedZone("CST", 8*3600)); err == nil {
				expiry = t.Unix()
			}
		}
		if exp := strVal(row["leaseExpireTime"]); exp != "" {
			if note != "" {
				note += " · "
			}
			note += "到期 " + exp
		}
	case "出售":
		pd, _ := row["productDetail"].(map[string]any)
		name = strVal(pd["commodityName"])
		if name == "" {
			name = fmt.Sprintf("批量订单 · %s 件", firstNonEmpty(strVal(row["commodityNum"]), "?"))
		}
		status = firstNonEmpty(strVal(row["orderStatusName"]), "待核实")
		if ft := int64(toFloat(row["finishOrderTime"])); ft > 0 {
			note = time.UnixMilli(ft).Format("2006-01-02 15:04")
		}
		if row["totalAmount"] != nil {
			money = fmt.Sprintf("¥%.2f", toFloat(row["totalAmount"])/100.0)
		}
	default: // 在售, 待租, 零CD
		name = strVal(row["name"])
		status = firstNonEmpty(strVal(row["statusDesc"]), kind)
		if kind == "在售" {
			money = strVal(row["sellAmountDesc"])
		} else if sl := strVal(row["shortLeaseAmount"]); sl != "" {
			money = "¥" + sl + "/天"
		}
		note = strVal(row["exteriorName"])
		asset = strVal(row["steamAssetId"])
	}

	number := firstNonEmpty(strVal(row["orderNo"]), strVal(row["orderId"]))
	return store.ItemRow{
		DailyCents: daily, Expiry: expiry, Asset: asset,
		Name:   name,
		Status: status,
		Note:   note,
		Money:  money,
		Number: number,
	}
}

func strVal(v any) string {
	if v == nil {
		return ""
	}
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return fmt.Sprint(v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
