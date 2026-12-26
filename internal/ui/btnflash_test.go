package ui

import (
	"testing"
	"time"

	"it-ops-tookits/internal/events"
)

// TestBtnFlashLifecycle 验证按钮完成高亮的生命周期：设置后立即生效、成功 / 失败可区分、到期自动恢复。
func TestBtnFlashLifecycle(t *testing.T) {
	app, tt, _ := newTestApp(t)
	tt.Frame() // 保证 a.svc 已注入（flashBtn 内部会请求重绘）

	key := "test|btn"
	app.flashBtn(key, true)
	if ok, active := app.btnFlashing(key); !active || !ok {
		t.Fatalf("成功高亮应立即生效: ok=%v active=%v", ok, active)
	}
	app.flashBtn(key, false)
	if ok, active := app.btnFlashing(key); !active || ok {
		t.Fatalf("失败高亮应覆盖为失败: ok=%v active=%v", ok, active)
	}

	// 到期自动恢复：超过 btnFlashDur 后高亮失效（无需再次点击 / 刷新）。
	time.Sleep(btnFlashDur + 150*time.Millisecond)
	if _, active := app.btnFlashing(key); active {
		t.Fatalf("高亮应在 %v 后自动恢复", btnFlashDur)
	}
}

// TestActionFlashFromToastAndDone 验证动作结果 → 按钮高亮的关联：Toast(false) 的业务失败不被 Done 的成功覆盖；
// 行内动作只高亮对应那一行的按钮，不串到同动作的非行内按钮。
func TestActionFlashFromToastAndDone(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	if ts == nil {
		t.Fatal("缺少 syslog-send 状态")
	}
	if ts.launches == nil {
		ts.launches = map[string]*actLaunch{}
	}

	// ① Toast(false) 已报告业务失败，动作本身仍返回 nil（Done OK=true）→ 仍按失败高亮
	ts.launches["probe"] = &actLaunch{}
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Action: "probe", Kind: events.KindToast, Msg: "未命中", OK: false})
	if ok, active := app.actFlash(sendToolID, "probe", ""); !active || ok {
		t.Fatalf("Toast(false) 应让按钮闪红: ok=%v active=%v", ok, active)
	}
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Action: "probe", Kind: events.KindDone, OK: true})
	if ok, active := app.actFlash(sendToolID, "probe", ""); !active || ok {
		t.Fatalf("Done 成功但此前 Toast 已报失败 → 仍应闪红: ok=%v active=%v", ok, active)
	}
	if _, has := ts.launches["probe"]; has {
		t.Errorf("Done 后应清理该动作的高亮线索")
	}

	// ② 没有 Toast 的普通动作：Done OK=true → 成功高亮；行内动作按行 ID 精确匹配
	ts.launches["save"] = &actLaunch{rowID: "r1"}
	app.applyEvent(events.UiEvent{ToolID: sendToolID, Action: "save", Kind: events.KindDone, OK: true})
	if ok, active := app.actFlash(sendToolID, "save", "r1"); !active || !ok {
		t.Fatalf("行内动作 Done 成功应按行 ID 高亮: ok=%v active=%v", ok, active)
	}
	if _, active := app.actFlash(sendToolID, "save", ""); active {
		t.Errorf("行内高亮不应串到同动作的非行内按钮")
	}
}

// TestFormActionButtonFlash 通用表单工具：点「预解析模板」→ 动作完成 → 表单按钮短暂高亮（成功绿）。
func TestFormActionButtonFlash(t *testing.T) {
	app, tt, _ := newTestApp(t)
	app.openToolTab("syslog-template")
	tt.Frame()
	if err := tt.Click("新建模板"); err != nil {
		t.Fatalf("点击新建模板失败: %v", err)
	}
	tt.Frame()
	ts := app.toolStates["syslog-template"]
	if ts == nil {
		t.Fatal("缺少 syslog-template 状态")
	}
	fs := ts.forms["tpl-form"]
	if fs == nil {
		t.Fatal("缺少 tpl-form 表单状态")
	}
	fs.text["sample"] = `<190>Dec 22 10:00:04 rt-01 sshd[1234]: Accepted password for admin`
	tt.Frame()
	if err := tt.Click("预解析模板"); err != nil {
		t.Fatalf("点击预解析模板失败: %v", err)
	}
	ok := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if fok, active := app.actFlash("syslog-template", "probe", ""); active && fok {
			ok = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ok {
		t.Fatal("预解析模板完成后按钮应短暂高亮（成功绿）")
	}
	saveOpsShot(t, tt, "btnflash-template-probe.png")
}
