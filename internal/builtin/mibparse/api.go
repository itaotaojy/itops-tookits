package mibparse

import (
	"it-ops-tookits/internal/model"
)

// 本文件暴露只读数据访问方法，供 UI「MIB 解析 · F 仪器台」整页直接查库渲染
// （任务 / 文件 / OID 条目）。不修改通用 tool.Tool SPI，旧通用页签仍可复用同一批数据。

// TaskList 分页查询解析任务（按 id 倒序；search 非空时按源路径模糊匹配）。
func (t *Tool) TaskList(search string, page, size int) ([]model.ParseTask, int, error) {
	return t.st.ListParseTasks(search, page, size)
}

// TaskByID 按 ID 读取解析任务（不存在返回 nil, nil）。
func (t *Tool) TaskByID(id int64) (*model.ParseTask, error) {
	return t.st.GetParseTask(id)
}

// TaskFiles 读取某任务的文件明细（成功 / 失败 / 解析中）。
func (t *Tool) TaskFiles(taskID int64) ([]model.ParseFile, error) {
	return t.st.ListParseFiles(taskID)
}

// QueryEntries 按任务 + 搜索词分页查询 OID 条目（名称 / OID / 模块 模糊匹配，按 id 升序）。
func (t *Tool) QueryEntries(taskID int64, search string, page, size int) ([]model.OidEntry, int, error) {
	return t.st.QueryOids(taskID, search, page, size)
}
