package compliance

import (
	"code-pipeline/models"
	"code-pipeline/services/clients/codehub"
	"code-pipeline/services/svcerr"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (s *RemediationService) captureSnapshot(ctx context.Context, client codehub.Client, identity string, repo *models.ManagedRepository) (*RemediationSnapshot, error) {
	if client == nil {
		return nil, svcerr.NewServiceError(http.StatusServiceUnavailable, "CodeHub 客户端未配置")
	}
	repoStrID := strconv.Itoa(int(repo.ID))
	defaultBranch := repo.DefaultBranch
	if strings.TrimSpace(defaultBranch) == "" {
		defaultBranch = "master"
	}
	callbackURL := ""
	if s.cfg != nil {
		callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
	}

	var (
		wg           sync.WaitGroup
		remoteDetail *codehub.RemoteRepoDetail
		rdErr        error
		mrSetting    *codehub.RemoteMrSetting
		msErr        error
		protBranches []codehub.RemoteProtectedBranch
		pbErr        error
		verifySvcs   []codehub.RemoteVerifyService
		vsErr        error
		whRegistered bool
		whErr        error
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		remoteDetail, rdErr = client.GetRemoteRepoDetail(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		mrSetting, msErr = client.GetRemoteMrSetting(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		protBranches, pbErr = client.GetRemoteProtectedBranches(ctx, repoStrID)
	}()
	go func() {
		defer wg.Done()
		verifySvcs, vsErr = client.GetRemoteVerifyServices(ctx, repoStrID)
	}()

	effectiveCH := s.cfg.EffectiveCodeHubConfig()
	hasWebhookCfg := s.codehubClient != nil && s.cfg != nil &&
		(strings.TrimSpace(effectiveCH.BaseURL) != "" || strings.TrimSpace(effectiveCH.GetWebhooksURL) != "") &&
		strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
	if hasWebhookCfg {
		wg.Add(1)
		go func() {
			defer wg.Done()
			whRegistered, whErr = client.CheckWebhookRegistered(ctx, repoStrID, nil)
		}()
	}

	wg.Wait()

	if rdErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端仓库详情失败", identity, rdErr), rdErr)
	}
	if msErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端 MR 设置失败", identity, msErr), msErr)
	}
	if pbErr != nil {
		return nil, svcerr.WrapServiceError(http.StatusBadGateway, s.formatCodeHubErrMsgForIdentity("采集远端保护分支失败", identity, pbErr), pbErr)
	}
	if vsErr != nil {
		log.Printf("[Remediation] 采集仓库 %d mr_verify_services 告警: %v", repo.ID, vsErr)
	}
	if whErr != nil {
		log.Printf("[Remediation] 采集仓库 %d Webhook 状态告警: %v", repo.ID, whErr)
		whRegistered = repo.WebhookRegistered
	}

	if strings.TrimSpace(remoteDetail.DefaultBranch) != "" {
		defaultBranch = strings.TrimSpace(remoteDetail.DefaultBranch)
	}
	snap := &RemediationSnapshot{
		CapturedAt:           time.Now().UTC(),
		DefaultBranch:        defaultBranch,
		EmptyRepo:            remoteDetail.EmptyRepo,
		Visibility:           strings.TrimSpace(remoteDetail.Visibility),
		Security:             strings.TrimSpace(remoteDetail.Security),
		RequestAccessEnabled: remoteDetail.RequestAccessEnabled,
		MRSetting:            mrSetting,
		WebhookRegistered:    whRegistered,
	}

	if matchedPB := findProtectedBranchMatch(protBranches, defaultBranch); matchedPB != nil {
		copied := *matchedPB
		snap.ProtectedBranch = &copied
		snap.ProtectedExisted = true
	}

	if len(verifySvcs) > 0 {
		for i := range verifySvcs {
			svcURL := strings.TrimRight(strings.TrimSpace(verifySvcs[i].VerifyURL), "/")
			if callbackURL == "" || svcURL == callbackURL || strings.Contains(svcURL, callbackURL) {
				copied := verifySvcs[i]
				snap.VerifyService = &copied
				snap.VerifyExisted = true
				break
			}
		}
	}

	return snap, nil
}

// ComputePlanHash 对当前远端快照的关键配置态和基线 ID 计算确定性 SHA-256 签名，用于检测 Plan->Apply 期间配置漂移
func ComputePlanHash(snap *RemediationSnapshot, baselineID uint) string {
	if snap == nil {
		return ""
	}
	normalized := *snap
	normalized.CapturedAt = time.Time{}
	payload := struct {
		BaselineID uint                `json:"baseline_id"`
		Snapshot   RemediationSnapshot `json:"snapshot"`
	}{
		BaselineID: baselineID,
		Snapshot:   normalized,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *RemediationService) collectPreflightInfo(ctx context.Context, repo *models.ManagedRepository) remediationPreflightInfo {
	info := remediationPreflightInfo{}
	if s.cfg != nil {
		effectiveCH := s.cfg.EffectiveCodeHubConfig()
		info.hasWebhookCfg = s.codehubClient != nil && strings.TrimSpace(effectiveCH.WebhookCallbackURL) != ""
		info.callbackURL = strings.TrimRight(strings.TrimSpace(s.cfg.PipelineSystem.MergeGateCallbackURL), "/")
		info.hasMergeGateCfg = info.callbackURL != ""
	}

	if s.codeRepoRepo != nil {
		repoStrID := strconv.Itoa(int(repo.ID))
		if repos, err := s.codeRepoRepo.ListAll(ctx); err == nil {
			for i := range repos {
				cr := &repos[i]
				if strings.TrimSpace(cr.ProjectID) == repoStrID ||
					strings.EqualFold(strings.TrimSpace(cr.Name), strings.TrimSpace(repo.Name)) ||
					(repo.SSHURL != "" && cr.URL == repo.SSHURL) ||
					(repo.HTTPURL != "" && cr.HTTPURL == repo.HTTPURL) {
					if strings.TrimSpace(cr.CodeCheckerTaskID) != "" {
						info.hasCodeCheck = true
					}
					if s.pipelineRepo != nil {
						if schemes, sErr := s.pipelineRepo.ListSchemes(ctx, nil, &cr.ID); sErr == nil {
							for _, sc := range schemes {
								info.hasPipeline = true
								if strings.TrimSpace(sc.CodeCheckerTaskID) != "" {
									info.hasCodeCheck = true
								}
							}
						}
					}
					break
				}
			}
		} else {
			log.Printf("[Remediation] Pre-flight 查询代码仓镜像失败: %v", err)
		}
	}

	if s.committerRepo != nil {
		if accounts, err := s.committerRepo.ListActiveAccounts(ctx); err == nil {
			info.activeCommitters = len(accounts)
		} else {
			log.Printf("[Remediation] Pre-flight 查询活跃 Committer 失败: %v", err)
		}
	}

	return info
}

func (s *RemediationService) loadBaselineRules(ctx context.Context, repo *models.ManagedRepository) (*models.ComplianceBaseline, []models.ComplianceRule, error) {
	baseline, err := s.complianceSvc.ResolveBaselineForRepo(ctx, repo)
	if err != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "获取合规基线失败", err)
	}
	var rules []models.ComplianceRule
	if uErr := json.Unmarshal(baseline.Rules, &rules); uErr != nil {
		return nil, nil, svcerr.WrapServiceError(http.StatusInternalServerError, "解析合规基线规则失败", uErr)
	}
	return baseline, rules, nil
}
