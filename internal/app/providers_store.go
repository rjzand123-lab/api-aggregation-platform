// 供应商（providers）表数据访问与纯函数校验：CRUD、code 唯一、删除前校验无渠道。
package app

import (
	"errors"
	"regexp"
	"strings"

	"aiapigo/internal/mydb"
)

// tableProviders 供应商表名常量（SQL 只引用固定标识符）。
const tableProviders = "providers"

// providerCols providers 表固定列清单（不含动态拼列）。
const providerCols = "id, code, name, kind, website, status, remark, created_at, updated_at"

// Provider providers 表行。
type Provider struct {
	ID        int    `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Website   string `json:"website"`
	Status    int    `json:"status"`
	Remark    string `json:"remark"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// ProviderInput provider_save 入参；Status 为 nil 表示未提交（新增默认 1，更新保持原值）。
type ProviderInput struct {
	ID      int
	Code    string
	Name    string
	Kind    string
	Website string
	Status  *int
	Remark  string
}

var providerCodeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidateProviderInput 纯函数校验与归一；返回中文错误文案（空串=通过）。
func ValidateProviderInput(in ProviderInput) (ProviderInput, string) {
	in.Code = strings.ToLower(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	in.Website = strings.TrimSpace(in.Website)
	in.Remark = strings.TrimSpace(in.Remark)
	if in.Code == "" {
		return in, "供应商 code 不能为空"
	}
	if !providerCodeRe.MatchString(in.Code) {
		return in, "供应商 code 只能包含小写字母、数字、下划线和短横线（≤64 字符）"
	}
	if in.Name == "" {
		return in, "供应商名称不能为空"
	}
	if len([]rune(in.Name)) > 100 {
		return in, "供应商名称过长（上限 100 字符）"
	}
	switch in.Kind {
	case "", "official", "aggregator", "relay":
	default:
		return in, "供应商类型只能是 official、aggregator 或 relay"
	}
	if len([]rune(in.Website)) > 255 {
		return in, "供应商网址过长（上限 255 字符）"
	}
	if len([]rune(in.Remark)) > 255 {
		return in, "备注过长（上限 255 字符）"
	}
	if in.Status != nil && *in.Status != 0 && *in.Status != 1 {
		return in, "供应商状态只能是 0（停用）或 1（启用）"
	}
	return in, ""
}

// ProviderChannelBlockMessage 纯函数：供应商下仍有渠道时返回拒绝删除文案（0 个返回空串）。
func ProviderChannelBlockMessage(channelCount int) string {
	if channelCount <= 0 {
		return ""
	}
	return "该供应商下仍有 " + Itoa(channelCount) + " 个渠道，不能删除；请先调整渠道归属，或将供应商设为停用（status=0）"
}

// providerRowToModel 行 → Provider。
func providerRowToModel(r map[string]any) Provider {
	return Provider{
		ID:        intOf(r, "id"),
		Code:      strOf(r, "code"),
		Name:      strOf(r, "name"),
		Kind:      strOf(r, "kind"),
		Website:   strOf(r, "website"),
		Status:    intOf(r, "status"),
		Remark:    strOf(r, "remark"),
		CreatedAt: strOf(r, "created_at"),
		UpdatedAt: strOf(r, "updated_at"),
	}
}

// ListProviders 全部供应商，启用优先、id 升序。
func (a *App) ListProviders() ([]Provider, error) {
	if a == nil || a.DB == nil {
		return nil, errors.New("数据库不可用")
	}
	rows, err := a.DB.Query("SELECT " + providerCols + " FROM " + tableProviders + " ORDER BY status DESC, id ASC")
	if err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(rows))
	for _, r := range rows {
		out = append(out, providerRowToModel(r))
	}
	return out, nil
}

// providerByID 按主键取供应商；不存在返回 (nil,nil)。
func (a *App) providerByID(id int) (*Provider, error) {
	row, err := a.DB.QueryRow("SELECT "+providerCols+" FROM "+tableProviders+" WHERE id = ? LIMIT 1", id)
	if err == mydb.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := providerRowToModel(row)
	return &p, nil
}

// SaveProvider 新增/更新供应商，返回 (id, 中文错误文案)。
func (a *App) SaveProvider(in ProviderInput) (int, string) {
	if a == nil || a.DB == nil {
		return 0, "数据库不可用"
	}
	in, msg := ValidateProviderInput(in)
	if msg != "" {
		return 0, msg
	}
	row, err := a.DB.QueryRow("SELECT id FROM "+tableProviders+" WHERE code = ? LIMIT 1", in.Code)
	if err != nil && err != mydb.ErrNoRows {
		return 0, "查询供应商失败"
	}
	if err == nil && row != nil {
		if existing := intOf(row, "id"); existing != in.ID {
			return 0, "供应商 code 已存在：" + in.Code
		}
	}
	if in.ID > 0 {
		old, err := a.providerByID(in.ID)
		if err != nil {
			return 0, "查询供应商失败"
		}
		if old == nil {
			return 0, "供应商不存在"
		}
		status := old.Status
		if in.Status != nil {
			status = *in.Status
		}
		if _, _, err := a.DB.Exec(
			"UPDATE "+tableProviders+" SET code=?, name=?, kind=?, website=?, status=?, remark=? WHERE id = ?",
			in.Code, in.Name, in.Kind, in.Website, status, in.Remark, in.ID); err != nil {
			if isDuplicateRowErr(err) {
				return 0, "供应商 code 已存在：" + in.Code
			}
			return 0, "更新供应商失败"
		}
		return in.ID, ""
	}
	status := 1
	if in.Status != nil {
		status = *in.Status
	}
	_, lastID, err := a.DB.Exec(
		"INSERT INTO "+tableProviders+" (code, name, kind, website, status, remark) VALUES (?,?,?,?,?,?)",
		in.Code, in.Name, in.Kind, in.Website, status, in.Remark)
	if err != nil {
		if isDuplicateRowErr(err) {
			return 0, "供应商 code 已存在：" + in.Code
		}
		return 0, "保存供应商失败"
	}
	return int(lastID), ""
}

// DeleteProvider 无渠道才物理删除；有渠道返回提示停用的中文错误。
func (a *App) DeleteProvider(id int) string {
	if a == nil || a.DB == nil {
		return "数据库不可用"
	}
	if id <= 0 {
		return "供应商 ID 无效"
	}
	var cnt int
	if row, err := a.DB.QueryRow("SELECT COUNT(*) AS c FROM "+tableAPISources+" WHERE provider_id = ?", id); err == nil && row != nil {
		cnt = intOf(row, "c")
	} else if err != nil && err != mydb.ErrNoRows {
		return "查询供应商下渠道失败"
	}
	if msg := ProviderChannelBlockMessage(cnt); msg != "" {
		return msg
	}
	affected, _, err := a.DB.Exec("DELETE FROM "+tableProviders+" WHERE id = ?", id)
	if err != nil {
		return "删除供应商失败"
	}
	if affected == 0 {
		return "供应商不存在"
	}
	return ""
}
