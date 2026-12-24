package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Steamauto/Steamauto-go/internal/logger"
	"github.com/Steamauto/Steamauto-go/internal/uu"
)

func (m *Manager) runUUAutoAccept(ctx context.Context) {
	cfg := m.cfgStore.Get().UUAutoAccept
	interval := time.Duration(cfg.Interval) * time.Second
	ignored := make(map[string]int)

	for {
		uid := m.uu.Status().UserID
		opID := m.log.Begin("UUAutoAccept", "检查悠悠有品待发货订单 (轮询间隔 %ds)", cfg.Interval)
		m.monitor.RecordEvent(uid, "检查待发货", cfg.Interval)
		m.uu.SendDeviceInfoCtx(ctx)

		items, err := m.uu.GetWaitDeliverListCtx(ctx)
		if err != nil {
			if ctx.Err() != nil {
				m.log.End(opID, logger.LevelWarn, "任务已停止")
				return
			}
			m.updateState("uu_auto_accept", true, err.Error())
			m.monitor.RecordEvent(uid, "检查异常 · "+err.Error(), cfg.Interval)
			if errors.Is(err, uu.ErrLoginExpired) {
				st := m.steam.Status()
				m.log.End(opID, logger.LevelError, "悠悠登录已失效，任务已暂停")
				m.notifier.Send("悠悠有品登录失效", "检测到悠悠有品登录已失效，请在 Web 控制台重新登录", st.Username, st.SteamID)
				return
			}
			m.log.End(opID, logger.LevelWarn, "获取待发货列表失败: %v", err)
		} else {
			m.updateState("uu_auto_accept", true, "")
			acceptedCount := 0
			failedCount := 0
			for i, item := range items {
				if ctx.Err() != nil {
					m.log.End(opID, logger.LevelWarn, "任务已停止")
					return
				}
				if item.OfferID == "" {
					m.monitor.RecordOffer(uid, item.OrderID, item.ItemName, "", "需手动处理")
					continue
				}
				if count, ok := ignored[item.OfferID]; ok && count <= 10 {
					ignored[item.OfferID] = count + 1
					continue
				}
				accID := m.log.Begin("UUAutoAccept", "接受悠悠报价: %s (报价 %s)", item.ItemName, item.OfferID)
				if err := m.steam.AcceptTradeOffer(item.OfferID); err != nil {
					failedCount++
					m.log.End(accID, logger.LevelError, "接受失败: %v", err)
					m.monitor.RecordOffer(uid, item.OrderID, item.ItemName, item.OfferID, "处理失败")
					st := m.steam.Status()
					m.notifier.Send("接受报价失败", fmt.Sprintf("发货平台：悠悠有品\n发货饰品：%s\n报价号：%s\n原因：%v", item.ItemName, item.OfferID, err), st.Username, st.SteamID)
				} else {
					ignored[item.OfferID] = 1
					acceptedCount++
					m.log.End(accID, logger.LevelInfo, "接受报价完成")
					m.monitor.RecordOffer(uid, item.OrderID, item.ItemName, item.OfferID, "已处理")
					st := m.steam.Status()
					m.notifier.Send("接受报价成功", fmt.Sprintf("发货平台：悠悠有品\n发货饰品：%s\n报价号：%s", item.ItemName, item.OfferID), st.Username, st.SteamID)
					if i < len(items)-1 {
						if !sleepCtx(ctx, 5*time.Second) {
							return
						}
					}
				}
			}
			m.monitor.RecordEvent(uid, fmt.Sprintf("检查结束 · 返回 %d 条报价记录", len(items)), cfg.Interval)
			if failedCount > 0 {
				m.log.End(opID, logger.LevelWarn, "待发货 %d 单 · 成功 %d / 失败 %d", len(items), acceptedCount, failedCount)
			} else {
				m.log.End(opID, logger.LevelInfo, "待发货 %d 单 · 已处理 %d 单", len(items), acceptedCount)
			}
		}

		if !sleepCtx(ctx, interval) {
			return
		}
	}
}
