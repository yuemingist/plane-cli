package cli

import (
	"errors"
	"strings"

	"github.com/foae/plane-cli/v2/internal/config"
	"github.com/foae/plane-cli/v2/internal/output"
)

const readOnlyRecovery = "请先用 plane-cli profile list 核对权限。仅在已获写授权后使用受控构建与对应的受控配置。"

func transportRecovery(err error, p config.Profile) {
	var e *output.Error
	if !errors.As(err, &e) || e.Exit != 4 || e.OutcomeUnknown {
		return
	}
	e.Message = "无法连接到已批准的目标实例"
	if p.ProdApproved {
		e.Recovery = "请检查生产 HTTPS 服务或本机 SSH 加密隧道及监听端口，再运行 plane-cli profile doctor --online。"
	} else {
		e.Recovery = "请检查开发容器或远程开发隧道（:8000），再运行 plane-cli profile doctor --online。"
	}
}

// Only local, trusted codes select guidance. Never interpolate upstream prose,
// user-provided flag values, URLs, or credentials into recovery commands.
func localRecovery(e *output.Error) {
	if e.Recovery != "" {
		return
	}
	switch {
	case e.OutcomeUnknown:
		e.Message = "写入结果未知，无法确认是否已生效"
		e.Recovery = "请先回读对应记录并核对审计，勿直接重试写操作。"
	case e.Code == "partial_failure":
		e.Message = "批量操作部分失败"
		e.Recovery = "请核对 failed 中的条目及实际结果，禁止整批重试。"
	case e.Code == "confirmation_required":
		e.Message = "操作缺少 --yes 确认，未发送请求"
		e.Recovery = "请先用 --dry-run 预览，核实目标和字段后再追加 --yes。"
		if e.Command == "profile remove" {
			e.Recovery = "请确认要移除的配置名称后显式传入 --yes。"
		}
		if _, ok := highImpactSpec(e.Command); ok {
			e.Recovery = approvalRecovery
		}
	case e.Code == "high_impact_approval_required":
		e.Recovery = approvalRecovery
	case e.Code == "operation_unavailable":
		e.Recovery = readOnlyRecovery
	case e.Code == "unsupported_version":
		e.Recovery = "请使用 --api-version v1，并检查当前 profile 和环境变量。"
	case e.Code == "configuration_error":
		switch e.Message {
		case config.ErrProdApproval.Error():
			e.Recovery = "请确认是自建受控实例，再显式追加 --allow-prod；明文服务须先建立本机 SSH 隧道。"
		case config.ErrProdTransport.Error():
			e.Recovery = "请使用 https://，或建立 SSH 隧道（ssh -N -L 127.0.0.1:18080:127.0.0.1:80 user@host），将 --base-url 设为 http://127.0.0.1:18080。"
		case config.ErrControlledModeDisabled.Error():
			e.Recovery = "请使用受控写构建并切换至 controlled-write profile，或改用 read-only profile。"
		default:
			e.Recovery = "请用 plane-cli profile show 核对目标与角色，使用 --profile 选择已批准配置；未配置请先运行 plane-cli profile set --help。"
		}
	case e.Code == "authentication_required":
		e.Message = "未检测到 PLANE_CLI_API_KEY，已拦截请求"
		e.Recovery = "请通过安全环境注入 PLANE_CLI_API_KEY；不要写入配置文件或命令行参数。"
	case e.Code == "usage_error":
		e.Recovery = "请运行 plane-cli schema 查看对应命令的参数类型、必填项和互斥关系。"
	case e.Code == "concurrency_conflict":
		e.Recovery = "请先用 get 回读最新状态与 updated_at，人工确认无冲突后再提交。"
	case e.HTTPStatus == 400 && e.UpstreamCode == "workflow_transition_not_allowed":
		e.Message = "工作流不允许该状态变更"
		e.Recovery = "请先查看 workflow list-transitions 核对允许的流转，勿自动跳过状态。"
	case e.HTTPStatus == 401:
		e.Message = "身份凭据无效或已失效"
		e.Recovery = "请检查 PLANE_CLI_API_KEY 的有效性和实例归属，勿打印密钥。"
	case e.HTTPStatus == 403:
		e.Message = "当前账号无权执行该操作"
		e.Recovery = "请核对项目成员资格、角色权限和项目功能开关。"
	case e.HTTPStatus == 404 && strings.HasPrefix(e.Command, "wiki "):
		e.Message = "Wiki 不可见或不存在"
		e.Recovery = "请核对 Wiki 是否已开启及访问权限，禁止绕过。"
	case e.HTTPStatus == 409 || e.HTTPStatus == 428:
		e.Message = "目标版本或业务数据发生冲突"
		e.Recovery = "请先回读最新数据并核实外部标识；仪表盘操作请核对带双引号的 If-Match 版本。"
	case e.HTTPStatus == 429:
		e.Message = "请求受到限流"
		e.Recovery = "请按 Retry-After 等待，仅对支持的只读操作显式重试。"
	case e.Exit == 4:
		e.Recovery = "请检查网络与目标服务，通过 plane-cli profile doctor 检查配置。"
	case e.Exit == 5:
		e.Recovery = "请核对当前 API 契约、输入与目标权限，勿盲目重试。"
	}
}

const approvalRecovery = "请先用 --dry-run 核对影响范围，获得人工审批后再同时追加 --allow-high-impact --yes。"
