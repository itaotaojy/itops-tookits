package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// 本轮改造：去掉浮在页面底部的全局提示条（toastBar），所有完成 / 失败反馈改为「按钮原地高亮」——
// 成功绿、失败红，约 1.8 秒后自动恢复常态。不新增任何浮层 / 条状区域，页面布局框架保持不变。

// btnFlashDur 是按钮「完成高亮」的持续时间：到期自动恢复常态（即使没有后续输入也会自行重绘）。
const btnFlashDur = 1800 * time.Millisecond

// btnFlash 记录某个按钮最近一次点击 / 动作的结果。
type btnFlash struct {
	ok bool
	at time.Time
}

// flashBtn 让某个按钮短暂高亮（成功绿 / 失败红），到期后自动恢复。
func (a *App) flashBtn(key string, ok bool) {
	if key == "" {
		return
	}
	if a.flashes == nil {
		a.flashes = map[string]btnFlash{}
	}
	now := time.Now()
	a.flashes[key] = btnFlash{ok: ok, at: now}
	// 立即排一帧重绘，让高亮当帧可见；到期再由 later 排一帧恢复常态。
	a.post(func() {})
	a.later(btnFlashDur, func() {
		if f, has := a.flashes[key]; has && f.at.Equal(now) {
			delete(a.flashes, key)
		}
	})
}

// btnFlashing 查询某个按钮是否处于完成高亮态及其结果。
func (a *App) btnFlashing(key string) (ok, active bool) {
	f, has := a.flashes[key]
	if !has {
		return false, false
	}
	if time.Since(f.at) >= btnFlashDur {
		return false, false
	}
	return f.ok, true
}

// actFlashKey 是工具动作按钮的高亮键：同一工具 + 同一动作（+ 列表行内动作时的行 ID）。
func actFlashKey(toolID, actionID, rowID string) string {
	if rowID == "" {
		return "act|" + toolID + "|" + actionID
	}
	return "act|" + toolID + "|" + actionID + "|" + rowID
}

// actFlash 查询工具动作按钮（可选指定列表行）是否处于完成高亮态。
func (a *App) actFlash(toolID, actionID, rowID string) (ok, active bool) {
	return a.btnFlashing(actFlashKey(toolID, actionID, rowID))
}

// styleAppBtn 给通用页面的按钮套上完成高亮配色（成功绿 / 失败红）；非高亮态原样返回。
// 关键：只改颜色，不改尺寸 / 位置，不增减任何节点，所以不会影响页面布局框架。
func (a *App) styleAppBtn(e ui.Element, p appPalette, key string) ui.Element {
	ok, active := a.btnFlashing(key)
	if !active {
		return e
	}
	return flashBtnColors(e, p, false, ok)
}

// flashBtnColors 把按钮着色为完成高亮（成功绿 / 失败红）；primary 为 true 时用实心底 + 白字保证对比度。
func flashBtnColors(e ui.Element, p appPalette, primary, ok bool) ui.Element {
	if primary {
		if ok {
			return e.Background(p.Success).TextColor(p.AccentText).BorderColor(p.Success)
		}
		return e.Background(p.Danger).TextColor(p.AccentText).BorderColor(p.Danger)
	}
	if ok {
		return e.Background(p.SuccessSoft).TextColor(p.SuccessText).BorderColor(p.Success)
	}
	return e.Background(p.DangerSoft).TextColor(p.DangerText).BorderColor(p.Danger)
}
