package ui

import (
	"strings"
	"testing"
	"time"

	"it-ops-tookits/internal/tool"
)

// waitSendProfiles 轮询直到条件满足（后台动作完成 + dataVersion 刷新后顶层重新读配置档）。
func waitSendProfiles(t *testing.T, tt interface{ Frame() }, ts *toolState, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
		tt.Frame()
		if cond() {
			return true
		}
	}
	return false
}

// TestSendProfileDirtyHighlight 改配置 → 「保存配置档」高亮（dirty + 底部提示）；改回去恢复；保存成功后回到不亮。
func TestSendProfileDirtyHighlight(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]

	// 新建配置 = 干净态：不亮、无未保存提示
	if st.dirty {
		t.Fatalf("新建配置后不应是未保存状态")
	}
	if tt.HasText("配置已修改") {
		t.Errorf("干净态不应显示「配置已修改」提示")
	}

	// 粘贴原文 + 命名 → 属于配置修改：dirty + 高亮 + 提示
	fs.text["sample_raw"] = sendDemoSample
	fs.text["name"] = "工单-脏标记"
	tt.Frame()
	saveOpsShot(t, tt, "impl-send-dirty.png")
	if !st.dirty {
		t.Fatalf("改配置后 dirty 应为 true")
	}
	if !tt.HasText("配置已修改 · 未保存（点「保存配置档」保存）") {
		t.Errorf("未保存时底部应提示保存；文本=%v", tt.Texts())
	}
	if !tt.HasText("保存配置档") {
		t.Errorf("保存配置档按钮应在场")
	}

	// 保存成功 → 清 dirty，记住已保存名称
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	if !waitSendProfiles(t, tt, ts, func() bool { return !st.dirty && len(st.profEntries) == 1 }) {
		t.Fatalf("保存后应清 dirty 并刷新配置档；dirty=%v entries=%d", st.dirty, len(st.profEntries))
	}
	if st.savedName != "工单-脏标记" || ts.detailID != "工单-脏标记" {
		t.Errorf("保存后应记住配置档名：savedName=%q detailID=%q", st.savedName, ts.detailID)
	}
	if tt.HasText("配置已修改") {
		t.Errorf("保存成功后不应再显示未保存提示")
	}

	// 改端口 → dirty；改回原值 → 恢复干净
	fs.text["port"] = "2514"
	tt.Frame()
	if !st.dirty {
		t.Errorf("改端口后 dirty 应为 true")
	}
	fs.text["port"] = "1514"
	tt.Frame()
	if st.dirty {
		t.Errorf("改回原值后 dirty 应恢复 false")
	}

	// 只改配置名称也算修改；保存后仍是一个配置档（原地重命名）
	fs.text["name"] = "工单-再改个名"
	tt.Frame()
	if !st.dirty {
		t.Errorf("只改配置名称也应标为未保存")
	}
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	if !waitSendProfiles(t, tt, ts, func() bool { return !st.dirty && st.savedName == "工单-再改个名" }) {
		t.Fatalf("改名保存后应清 dirty 并记住新名；dirty=%v savedName=%q entries=%d", st.dirty, st.savedName, len(st.profEntries))
	}
	if len(st.profEntries) != 1 {
		t.Errorf("改名保存不应另存一份，配置档数应为 1，得到 %d", len(st.profEntries))
	}

	// 保存后再改 → 再次高亮
	fs.text["host"] = "10.1.1.1"
	tt.Frame()
	if !st.dirty {
		t.Errorf("保存后再修改应重新标为未保存")
	}
}

// TestSendProfileRename 改名保存 = 原地重命名原配置档（不另存一份）：
// 配置档列表只有新名称、旧名称无法再载入、标签页标题 / 最近配置 / detailID 同步；
// 新名称已被其他配置档占用时报错且不覆盖。
func TestSendProfileRename(t *testing.T) {
	app, tt, _ := newTestApp(t)
	enterSendConsole(t, tt)
	ts := app.toolStates[sendToolID]
	st := ts.send
	fs := ts.forms["send-form"]
	tl := app.reg.Get(sendToolID).(tool.ProfileLoader)

	// 保存「工单-A」
	fs.text["sample_raw"] = sendDemoSample
	fs.text["name"] = "工单-A"
	fs.text["host"] = "10.0.0.9"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	if !waitSendProfiles(t, tt, ts, func() bool { return len(st.profEntries) == 1 && st.savedName == "工单-A" && !st.dirty }) {
		t.Fatalf("工单-A 未保存成功；savedName=%q entries=%d dirty=%v", st.savedName, len(st.profEntries), st.dirty)
	}

	// 从首页卡片的方式打开一个带配置档的标签页（Profile=工单-A）
	app.openConfig(sendToolID, "工单-A", "工单-A", true)
	tt.Frame()
	tt.Frame()
	if ts.detailID != "工单-A" || st.savedName != "工单-A" || st.dirty {
		t.Fatalf("打开配置档后应关联 工单-A 且为干净态：detailID=%q savedName=%q dirty=%v", ts.detailID, st.savedName, st.dirty)
	}
	if fs.text["host"] != "10.0.0.9" || st.mode != sendModeRaw {
		t.Errorf("打开配置档应回填 host 与 raw 语义：host=%q mode=%q", fs.text["host"], st.mode)
	}

	// 改配置名称：工单-A → 工单-B
	fs.text["name"] = "工单-B"
	tt.Frame()
	if !st.dirty {
		t.Fatalf("改配置名称后应标为未保存")
	}
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	if !waitSendProfiles(t, tt, ts, func() bool {
		return len(st.profEntries) == 1 && st.profEntries[0].Title == "工单-B" && !st.dirty
	}) {
		t.Fatalf("改名保存后配置档列表应只剩 工单-B；entries=%v dirty=%v", st.profEntries, st.dirty)
	}
	// 旧名称不能再载入；新名称可载入且配置内容保留
	if _, err := tl.LoadEntry("工单-A"); err == nil {
		t.Errorf("旧名称「工单-A」不应还能载入（应已原地改名）")
	}
	params, err := tl.LoadEntry("工单-B")
	if err != nil {
		t.Fatalf("新名称「工单-B」应能载入: %v", err)
	}
	if params["name"] != "工单-B" || params["host"] != "10.0.0.9" {
		t.Errorf("改名后配置内容应保留：name=%v host=%v", params["name"], params["host"])
	}
	// UI 状态同步：savedName / detailID / 标签页 / 最近配置
	if st.savedName != "工单-B" || ts.detailID != "工单-B" {
		t.Errorf("改名后 savedName=%q detailID=%q", st.savedName, ts.detailID)
	}
	hasB, hasA := false, false
	for _, tab := range app.tabs {
		if tab.ToolID != sendToolID {
			continue
		}
		if tab.Profile == "工单-B" && strings.Contains(tab.Title, "工单-B") {
			hasB = true
		}
		if tab.Profile == "工单-A" || strings.Contains(tab.Title, "工单-A") {
			hasA = true
		}
	}
	if !hasB || hasA {
		t.Errorf("标签页应随改名更新：hasB=%v hasA=%v tabs=%+v", hasB, hasA, app.tabs)
	}
	for _, r := range app.recent {
		if r.ToolID == sendToolID && r.Profile == "工单-A" {
			t.Errorf("最近配置不应残留旧名 工单-A")
		}
	}

	// 名称冲突：新建并另存一个「工单-C」，再把 工单-B 改名成 工单-C → 报错、不覆盖、dirty 保持
	app.newDetail(ts, app.reg.Get(sendToolID))
	tt.Frame()
	fs.text["sample_raw"] = sendDemoSample
	fs.text["name"] = "工单-C"
	fs.text["host"] = "10.0.0.7"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	if !waitSendProfiles(t, tt, ts, func() bool { return len(st.profEntries) == 2 && st.savedName == "工单-C" && !st.dirty }) {
		t.Fatalf("新建配置应另存出第二个配置档 工单-C；savedName=%q entries=%d", st.savedName, len(st.profEntries))
	}
	// 回到 工单-B，把名称改成已被占用的 工单-C → 报错、不覆盖
	app.openConfig(sendToolID, "工单-B", "工单-B", false)
	tt.Frame()
	tt.Frame()
	if st.savedName != "工单-B" {
		t.Fatalf("应已切回 工单-B，savedName=%q", st.savedName)
	}
	fs.text["name"] = "工单-C"
	tt.Frame()
	if err := tt.Click("保存配置档"); err != nil {
		t.Fatalf("点击保存配置档失败: %v", err)
	}
	lv := ts.firstLogView(ts.pageID)
	if !waitSendProfiles(t, tt, ts, func() bool {
		if ts.running["save_profile"] != nil {
			return false
		}
		for _, ln := range logTexts(ts, lv) {
			if strings.Contains(ln, "已被占用") {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("名称冲突应报错「已被占用」；logs=%v", logTexts(ts, lv))
	}
	tt.Frame()
	if st.savedName != "工单-B" || !st.dirty {
		t.Errorf("名称冲突保存失败后应保持 工单-B 且仍是未保存：savedName=%q dirty=%v", st.savedName, st.dirty)
	}
	// 两个配置档都还在，配置内容互不覆盖
	if pB, err := tl.LoadEntry("工单-B"); err != nil || pB["host"] != "10.0.0.9" {
		t.Errorf("工单-B 不应被覆盖：params=%v err=%v", pB, err)
	}
	if pC, err := tl.LoadEntry("工单-C"); err != nil || pC["host"] != "10.0.0.7" {
		t.Errorf("工单-C 不应被覆盖：params=%v err=%v", pC, err)
	}
}
