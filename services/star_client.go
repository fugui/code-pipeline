package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"code-pipeline/models"
	"code-pipeline/utils"
)

// StarQueryRequest Star smartSheet 查询请求体
type StarQueryRequest struct {
	Filters       map[string]interface{} `json:"filters"`
	SearchForm    map[string]interface{} `json:"searchForm"`
	ApplicationID string                 `json:"applicationId"`
	BusinessID    string                 `json:"businessId"`
	BizIsolation  string                 `json:"bizIsolation"`
	IsTreeConvert bool                   `json:"isTreeConvert"`
	TableDefineID string                 `json:"tableDefineId"`
}

// StarCommitterData Star smartSheet 返回的单条 Committer 记录
type StarCommitterData struct {
	Name        string `json:"name"`
	Account     string `json:"account"`
	AppointTime string `json:"appointTime"`
	Role        string `json:"role"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	ID          int    `json:"id"`
}

// StarPageVO Star smartSheet 分页信息
type StarPageVO struct {
	TotalRows  int `json:"totalRows"`
	CurPage    int `json:"curPage"`
	PageSize   int `json:"pageSize"`
	TotalPages int `json:"totalPages"`
}

// StarQueryData Star smartSheet 响应 data 部分
type StarQueryData struct {
	PageVO *StarPageVO         `json:"pageVO"`
	Result []StarCommitterData `json:"result"`
}

// StarQueryResponse Star smartSheet 查询响应顶层结构
type StarQueryResponse struct {
	Code int           `json:"code"`
	Data StarQueryData `json:"data"`
}

// StarClient 定义 Star smartSheet 数据拉取客户端接口
type StarClient interface {
	QueryCommitterList(ctx context.Context, pageNumber, pageSize int, contextHeaders map[string]string) (*StarQueryResponse, error)
	FetchAllCommitters(ctx context.Context, contextHeaders map[string]string) ([]StarCommitterData, error)
}

// HTTPStarClient 为 StarClient 的默认 HTTP 实现
type HTTPStarClient struct {
	cfg        models.StarSmartSheetConfig
	httpClient *http.Client
}

// NewStarClient 构造注入 StarSmartSheetConfig 与 *http.Client 的客户端
func NewStarClient(cfg models.StarSmartSheetConfig, httpClient *http.Client) *HTTPStarClient {
	return &HTTPStarClient{
		cfg:        cfg,
		httpClient: httpClient,
	}
}

// QueryCommitterList 查询单页 Star smartSheet Committer 列表
func (c *HTTPStarClient) QueryCommitterList(ctx context.Context, pageNumber, pageSize int, contextHeaders map[string]string) (*StarQueryResponse, error) {
	cfg := c.cfg
	if strings.TrimSpace(cfg.QueryURL) == "" {
		return nil, fmt.Errorf("star_smart_sheet.query_url is not configured")
	}

	apiURL := strings.ReplaceAll(cfg.QueryURL, "{PAGE_SIZE}", strconv.Itoa(pageSize))
	apiURL = strings.ReplaceAll(apiURL, "{PAGE_NUMBER}", strconv.Itoa(pageNumber))

	payload := StarQueryRequest{
		Filters:       map[string]interface{}{},
		SearchForm:    map[string]interface{}{},
		ApplicationID: cfg.ApplicationID,
		BusinessID:    cfg.BusinessID,
		BizIsolation:  "",
		IsTreeConvert: true,
		TableDefineID: cfg.TableDefineID,
	}

	reqHeaders := make(map[string]string, len(contextHeaders))
	for k, v := range contextHeaders {
		reqHeaders[k] = v
	}

	body, err := utils.SendHTTPRequestWithClient(ctx, c.httpClient, "POST", apiURL, payload, utils.HTTPOptions{
		Headers: reqHeaders,
	}, []int{http.StatusOK}, "QueryStarCommitterList")
	if err != nil {
		return nil, fmt.Errorf("请求 Star smartSheet Committer 列表失败: %w", err)
	}

	var resp StarQueryResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		log.Printf("[QueryStarCommitterList] 反序列化响应失败: %v, Body: %s", err, string(body))
		return nil, fmt.Errorf("解析 Star smartSheet 响应格式失败: %w", err)
	}

	return &resp, nil
}

// FetchAllCommitters 分页拉取全量 Committer 数据
func (c *HTTPStarClient) FetchAllCommitters(ctx context.Context, contextHeaders map[string]string) ([]StarCommitterData, error) {
	pageSize := c.cfg.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	var all []StarCommitterData
	page := 1
	for {
		resp, err := c.QueryCommitterList(ctx, page, pageSize, contextHeaders)
		if err != nil {
			return nil, err
		}
		all = append(all, resp.Data.Result...)
		if resp.Data.PageVO == nil || page >= resp.Data.PageVO.TotalPages {
			break
		}
		page++
	}
	return all, nil
}

// ExtractEmployeeDigits 从 Star account 中提取 8 位工号数字
// Star account 格式: 首字母 + 8 位工号 (如 x00017108 → 00017108)
func ExtractEmployeeDigits(account string) string {
	if len(account) < 8 {
		return ""
	}
	return account[len(account)-8:]
}

// SyncResult 同步结果摘要
type SyncResult struct {
	New              int  `json:"new"`
	Updated          int  `json:"updated"`
	Dismissed        int  `json:"dismissed"`
	AutoCreatedUsers int  `json:"auto_created_users"`
	TotalSynced      int  `json:"total_synced"`
	DeptSyncEnabled  bool `json:"dept_sync_enabled"`
	DeptSynced       int  `json:"dept_synced"`
	DeptSkipped      int  `json:"dept_skipped"`
	DeptFailed       int  `json:"dept_failed"`
}
