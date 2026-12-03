package services

import "code-pipeline/services/clients/codehub"

// CodeHub 客户端数据模型类型别名，供服务层与 HTTP 适配层共享
type (
	GitMr                 = codehub.GitMr
	RemoteRepoMember      = codehub.RemoteRepoMember
	RemoteRepoDetail      = codehub.RemoteRepoDetail
	RemoteMrSetting       = codehub.RemoteMrSetting
	RemoteBranchDetail    = codehub.RemoteBranchDetail
	RemoteProtectedBranch = codehub.RemoteProtectedBranch
	RemoteVerifyService   = codehub.RemoteVerifyService
	FlexibleLanguage      = codehub.FlexibleLanguage
	RemoteSubgroup        = codehub.RemoteSubgroup
	RemoteProject         = codehub.RemoteProject
)
