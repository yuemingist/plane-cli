package cli

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	skillassets "github.com/foae/plane-cli/v2"
	"github.com/foae/plane-cli/v2/internal/output"
	"github.com/foae/plane-cli/v2/internal/spec"
	"github.com/spf13/cobra"
)

func localSkillCommands() []spec.Command {
	apiFlag := spec.Flag{Name: "api-version", Type: "string", Binding: "/flags/api-version", Description: "仅支持 API v1（API v1 only）"}
	showSchema, _ := json.Marshal(object(fields{
		"arguments": arrayOf(nonempty(0), 0, 0),
		"flags": object(fields{
			"api-version": choices("v1"),
			"reference":   nonempty(0),
			"file":        nonempty(0),
			"list":        boolean(),
			"raw":         boolean(),
		}),
	}, "arguments", "flags"))
	exportSchema, _ := json.Marshal(object(fields{
		"arguments": arrayOf(nonempty(0), 0, 0),
		"flags": object(fields{
			"api-version": choices("v1"),
			"dir":         nonempty(0),
			"overwrite":   boolean(),
			"dry-run":     boolean(),
		}, "dir"),
	}, "arguments", "flags"))
	installSchema, _ := json.Marshal(object(fields{
		"arguments": arrayOf(nonempty(0), 0, 0),
		"flags": object(fields{
			"api-version": choices("v1"),
			"skills-dir":  nonempty(0),
			"yes":         boolean(),
			"overwrite":   boolean(),
			"dry-run":     boolean(),
			"check":       boolean(),
		}, "skills-dir"),
	}, "arguments", "flags"))

	return []spec.Command{
		{
			Path:       []string{"skill", "show"},
			Handler:    "skill-show",
			Summary:    "查看当前二进制内嵌的技能文档与文件清单（零网络、零落盘）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags: []spec.Flag{
						apiFlag,
						{Name: "reference", Type: "string", Binding: "/flags/reference", Description: "读取指定的 reference 文档名称或相对路径", ExclusiveWith: []string{"file", "list"}},
						{Name: "file", Type: "string", Binding: "/flags/file", Description: "读取内嵌技能包中的指定相对路径文件", ExclusiveWith: []string{"reference", "list"}},
						{Name: "list", Type: "boolean", Binding: "/flags/list", Description: "列出全部内嵌技能文件路径、行数、字节数与 SHA-256", ExclusiveWith: []string{"reference", "file", "raw"}},
						{Name: "raw", Type: "boolean", Binding: "/flags/raw", Description: "直接输出纯 Markdown 或 JSON 原文（不包 JSON 信封）", ExclusiveWith: []string{"list"}},
					},
					Schema: showSchema,
				},
			},
		},
		{
			Path:       []string{"skill", "export"},
			Handler:    "skill-export",
			Summary:    "导出自含技能目录至指定路径下的 plane-cli 子目录（离线）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags: []spec.Flag{
						apiFlag,
						{Name: "dir", Type: "string", Required: true, Binding: "/flags/dir", Description: "导出父目录路径（目标子目录固定为 plane-cli）"},
						{Name: "overwrite", Type: "boolean", Binding: "/flags/overwrite", Description: "允许覆盖已存在的受管 plane-cli 导出目录"},
						{Name: "dry-run", Type: "boolean", Binding: "/flags/dry-run", Description: "仅预览导出路径与文件清单，不写入磁盘"},
					},
					Schema: exportSchema,
				},
			},
		},
		{
			Path:       []string{"skill", "install"},
			Handler:    "skill-install",
			Summary:    "安装或校验与当前二进制版本、模式精确匹配的宿主技能目录（离线）",
			Local:      true,
			SideEffect: "none",
			Versions: map[string]spec.Variant{
				"v1": {
					Flags: []spec.Flag{
						apiFlag,
						{Name: "skills-dir", Type: "string", Required: true, Binding: "/flags/skills-dir", Description: "显式指定的宿主技能根目录（目标子目录固定为 plane-cli）"},
						{Name: "yes", Type: "boolean", Binding: "/flags/yes", Description: "显式确认向目标技能目录写入或更新文件"},
						{Name: "overwrite", Type: "boolean", Binding: "/flags/overwrite", Description: "允许覆盖版本漂移或跨模式的受管技能目录（须同时传 --yes）", ExclusiveWith: []string{"check"}},
						{Name: "dry-run", Type: "boolean", Binding: "/flags/dry-run", Description: "仅预览安装路径、冲突状态与校验结果，不写入磁盘", ExclusiveWith: []string{"check"}},
						{Name: "check", Type: "boolean", Binding: "/flags/check", Description: "只读核验已安装技能清单与逐文件哈希是否匹配当前构建", ExclusiveWith: []string{"overwrite", "dry-run"}},
					},
					Schema: installSchema,
				},
			},
		},
	}
}

func skillBundle(build Build) (*skillassets.Bundle, error) {
	mode, origin := LocalBuildMetadata()
	if build.Mode != "" {
		mode = build.Mode
	}
	if build.Origin != "" {
		origin = build.Origin
	}
	return skillassets.Render(skillassets.Identity{
		Version: build.Version,
		Commit:  build.Commit,
		Mode:    mode,
		Origin:  origin,
	})
}

func skillHandlers(build Build, out io.Writer) map[string]handler {
	return map[string]handler{
		"skill-show": func(cmd *cobra.Command, _ []string, _ fields) error {
			bundle, err := skillBundle(build)
			if err != nil {
				return &output.Error{Code: "configuration_error", Message: "当前构建未包含可用技能资源", Command: commandName(cmd), Exit: 1}
			}
			list, _ := cmd.Flags().GetBool("list")
			if list {
				return output.Success(out, commandName(cmd), fields{
					"files":    bundle.AllFiles(),
					"metadata": bundle.Metadata,
				})
			}
			relPath := "SKILL.md"
			if cmd.Flags().Changed("reference") {
				ref, _ := cmd.Flags().GetString("reference")
				ref = strings.TrimSpace(filepath.ToSlash(ref))
				if !strings.HasPrefix(ref, "references/") {
					ref = "references/" + ref
				}
				if !strings.HasSuffix(ref, ".md") {
					ref += ".md"
				}
				relPath = ref
			} else if cmd.Flags().Changed("file") {
				relPath, _ = cmd.Flags().GetString("file")
				relPath = strings.TrimSpace(filepath.ToSlash(relPath))
			}
			if err := skillassets.ValidMemberPath(relPath); err != nil {
				return usageError(cmd, "非法的技能文件路径")
			}
			file, ok := bundle.Get(relPath)
			if !ok {
				return usageError(cmd, "未找到指定的技能文件，请运行 plane-cli skill show --list 查看")
			}
			if raw, _ := cmd.Flags().GetBool("raw"); raw {
				_, err := out.Write(file.Data)
				if err != nil {
					return &output.Error{Code: "output_error", Message: "无法输出技能内容", Command: commandName(cmd), Exit: 1}
				}
				return nil
			}
			return output.Success(out, commandName(cmd), fields{
				"file":     file.Path,
				"content":  string(file.Data),
				"sha256":   file.SHA256,
				"bytes":    file.Bytes,
				"lines":    file.Lines,
				"metadata": bundle.Metadata,
			})
		},
		"skill-export": func(cmd *cobra.Command, _ []string, _ fields) error {
			bundle, err := skillBundle(build)
			if err != nil {
				return &output.Error{Code: "configuration_error", Message: "当前构建未包含可用技能资源", Command: commandName(cmd), Exit: 1}
			}
			dir, _ := cmd.Flags().GetString("dir")
			overwrite, _ := cmd.Flags().GetBool("overwrite")
			dry, _ := cmd.Flags().GetBool("dry-run")
			parent, err := validateSkillRootPath(cmd, dir)
			if err != nil {
				return err
			}
			targetDir := filepath.Join(parent, "plane-cli")
			state, err := inspectSkillParent(parent, bundle)
			if err != nil {
				return &output.Error{Code: "configuration_error", Message: err.Error(), Command: commandName(cmd), Exit: 1}
			}
			if state.Status == "unmanaged" || state.Status == "modified" {
				msg := "目标目录包含非受管或额外文件，拒绝覆盖"
				rec := "请更换空的 --dir 导出目录，或人工移走原目录后重试。"
				if state.Status == "modified" {
					msg = "目标目录存在本地改稿或非纯净文件，拒绝覆盖以保护本地修改"
					rec = "请先备份并移走目标目录中的本地修改后重试，或更换新的 --dir。"
				}
				return &output.Error{
					Code:     "skill_conflict",
					Message:  msg,
					Command:  commandName(cmd),
					Exit:     2,
					Recovery: rec,
				}
			}
			if dry {
				action := "would_export"
				if state.Status != "missing" {
					action = "conflict"
					if overwrite {
						action = "would_overwrite"
					}
				}
				return output.Success(out, commandName(cmd), fields{
					"action":     action,
					"target_dir": targetDir,
					"dry_run":    true,
					"files":      bundle.AllFiles(),
					"metadata":   bundle.Metadata,
				})
			}
			if state.Status != "missing" && !overwrite {
				return &output.Error{
					Code:     "skill_conflict",
					Message:  "导出目标目录已存在，拒绝静默覆盖",
					Command:  commandName(cmd),
					Exit:     2,
					Recovery: "如需覆盖现有受管导出目录请追加 --overwrite，或更换新的 --dir。",
				}
			}
			if err := writeSkillBundle(parent, bundle, state.Status != "missing"); err != nil {
				return &output.Error{Code: "configuration_error", Message: "写入导出目录失败: " + err.Error(), Command: commandName(cmd), Exit: 1, Recovery: "请检查目录权限与磁盘状态；若存在备份目录请核实后再操作。"}
			}
			return output.Success(out, commandName(cmd), fields{
				"action":     "exported",
				"target_dir": targetDir,
				"files":      bundle.AllFiles(),
				"metadata":   bundle.Metadata,
			})
		},
		"skill-install": func(cmd *cobra.Command, _ []string, _ fields) error {
			bundle, err := skillBundle(build)
			if err != nil || !skillassets.ValidCommit(bundle.Metadata.SourceCommit) {
				return &output.Error{
					Code:     "configuration_error",
					Message:  "当前二进制缺少有效构建提交信息或模式标识，拒绝安装技能",
					Command:  commandName(cmd),
					Exit:     1,
					Recovery: "请使用正式或 scripts/local-v1.sh 注入 commit 的构建产物。",
				}
			}
			rawDir, _ := cmd.Flags().GetString("skills-dir")
			overwrite, _ := cmd.Flags().GetBool("overwrite")
			yes, _ := cmd.Flags().GetBool("yes")
			dry, _ := cmd.Flags().GetBool("dry-run")
			checkOnly, _ := cmd.Flags().GetBool("check")

			parent, err := validateSkillRootPath(cmd, rawDir)
			if err != nil {
				return err
			}
			targetDir := filepath.Join(parent, "plane-cli")
			state, err := inspectSkillParent(parent, bundle)
			if err != nil {
				return &output.Error{Code: "configuration_error", Message: err.Error(), Command: commandName(cmd), Exit: 1}
			}
			if checkOnly {
				if state.Status != "up_to_date" {
					msg := "未在目标目录发现已安装技能"
					rec := fmt.Sprintf("请运行 plane-cli skill install --skills-dir %q --yes 进行安装。", parent)
					code := "skill_not_installed"
					switch state.Status {
					case "drift":
						code = "skill_drift"
						msg = "已安装技能的版本、模式或文件哈希与当前二进制不一致"
						rec = fmt.Sprintf("请运行 plane-cli skill install --skills-dir %q --overwrite --yes 重新同步。", parent)
					case "modified":
						code = "skill_modified"
						msg = "已安装技能目录存在本地改稿、文件缺失或未纳管文件，校验未通过"
						rec = fmt.Sprintf("请先备份并移走 %q 中的本地修改后，再运行 plane-cli skill install --skills-dir %q --yes。", targetDir, parent)
					case "unmanaged":
						code = "skill_conflict"
						msg = "目标目录存在非本工具托管目录，校验未通过"
						rec = "请人工核查并移走目标目录下的非受管文件后重试，或选择其他 --skills-dir。"
					}
					return &output.Error{Code: code, Message: msg, Command: commandName(cmd), Exit: 1, Recovery: rec}
				}
				return output.Success(out, commandName(cmd), fields{
					"action":     "up_to_date",
					"target_dir": targetDir,
					"matched":    true,
					"metadata":   bundle.Metadata,
				})
			}
			if state.Status == "unmanaged" || state.Status == "modified" {
				msg := "目标目录存在非本工具托管目录，拒绝覆盖以保护用户数据"
				rec := "请人工核查并移走目标目录下的非受管文件后重试，或选择其他 --skills-dir。"
				if state.Status == "modified" {
					msg = "已安装技能目录存在本地改稿、文件缺失或额外文件，拒绝覆盖（即使传入 --overwrite --yes 也不覆盖）"
					rec = fmt.Sprintf("请先备份并移走 %q 中的本地修改后重试，或选择其他 --skills-dir。", targetDir)
				}
				return &output.Error{
					Code:     "skill_conflict",
					Message:  msg,
					Command:  commandName(cmd),
					Exit:     2,
					Recovery: rec,
				}
			}

			if state.Status == "up_to_date" {
				return output.Success(out, commandName(cmd), fields{
					"action":     "up_to_date",
					"target_dir": targetDir,
					"dry_run":    dry,
					"metadata":   bundle.Metadata,
				})
			}

			if dry {
				action := "would_install"
				if state.Status == "drift" {
					action = "conflict"
					if overwrite {
						action = "would_overwrite"
					}
				}
				return output.Success(out, commandName(cmd), fields{
					"action":             action,
					"target_dir":         targetDir,
					"dry_run":            true,
					"installed_metadata": state.Installed,
					"expected_metadata":  bundle.Metadata,
				})
			}

			if state.Status == "drift" && !overwrite {
				return &output.Error{
					Code:     "skill_conflict",
					Message:  "已安装技能存在版本、模式或内容差异，拒绝静默覆盖",
					Command:  commandName(cmd),
					Exit:     2,
					Recovery: fmt.Sprintf("确认替换后请运行 plane-cli skill install --skills-dir %q --overwrite --yes。", parent),
				}
			}
			if !yes {
				return &output.Error{
					Code:     "confirmation_required",
					Message:  "安装或更新本地技能目录必须显式传入 --yes",
					Command:  commandName(cmd),
					Exit:     2,
					Recovery: fmt.Sprintf("请先用 --dry-run 预览，再追加 --yes 执行安装（覆盖旧版需同时加 --overwrite）。"),
				}
			}

			if err := writeSkillBundle(parent, bundle, state.Status == "drift"); err != nil {
				return &output.Error{Code: "configuration_error", Message: "安装技能目录失败: " + err.Error(), Command: commandName(cmd), Exit: 1, Recovery: "请检查目录权限与磁盘状态；若存在备份目录请核实后再操作。"}
			}
			action := "installed"
			if state.Status == "drift" {
				action = "updated"
			}
			return output.Success(out, commandName(cmd), fields{
				"action":     action,
				"target_dir": targetDir,
				"files":      bundle.AllFiles(),
				"metadata":   bundle.Metadata,
			})
		},
	}
}

type skillInstallState struct {
	Status    string
	Installed *skillassets.Metadata
}

func validateSkillRootPath(cmd *cobra.Command, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", usageError(cmd, "目标路径不能为空或包含控制字符")
	}
	for _, seg := range strings.Split(filepath.ToSlash(trimmed), "/") {
		if seg == ".." {
			return "", usageError(cmd, "目标路径不允许包含 .. 跳级段")
		}
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", usageError(cmd, "无法解析目标路径")
	}
	clean := filepath.Clean(abs)
	if clean == "/" {
		return "", usageError(cmd, "禁止以文件系统根目录作为技能目录")
	}
	if home, err := os.UserHomeDir(); err == nil {
		cleanHome := filepath.Clean(home)
		if clean == cleanHome {
			return "", usageError(cmd, "禁止直接以家目录作为目标技能目录，请指定子目录")
		}
		if evalClean, e1 := filepath.EvalSymlinks(clean); e1 == nil {
			if evalHome, e2 := filepath.EvalSymlinks(cleanHome); e2 == nil && evalClean == evalHome {
				return "", usageError(cmd, "禁止直接以家目录作为目标技能目录，请指定子目录")
			}
		}
	}
	if err := checkNoSymlinkChain(clean); err != nil {
		return "", &output.Error{Code: "configuration_error", Message: err.Error(), Command: commandName(cmd), Exit: 1}
	}
	return clean, nil
}

func checkNoSymlinkChain(abs string) error {
	info, err := os.Lstat(abs)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("目标技能根目录为符号链接或非目录，已拒绝")
		}
		if info.Mode().Perm()&0o022 != 0 && info.Mode()&os.ModeSticky == 0 {
			return errors.New("目标技能根目录权限过宽（可被他人写入），已拒绝")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法检查目标技能根目录")
	}
	// Walk existing ancestor directories so an attacker cannot plant a symlink parent.
	cur := filepath.Dir(abs)
	for cur != "/" && cur != "." {
		st, lerr := os.Lstat(cur)
		if errors.Is(lerr, os.ErrNotExist) {
			cur = filepath.Dir(cur)
			continue
		}
		if lerr != nil {
			return errors.New("无法检查上级目录状态")
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return errors.New("目标上级路径包含符号链接或非目录，已拒绝")
		}
		break
	}
	return nil
}

func inspectSkillParent(parent string, expected *skillassets.Bundle) (skillInstallState, error) {
	info, err := os.Lstat(parent)
	if errors.Is(err, os.ErrNotExist) {
		return skillInstallState{Status: "missing"}, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return skillInstallState{}, errors.New("目标父目录不可用或为符号链接")
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return skillInstallState{}, errors.New("无法安全打开目标技能根目录")
	}
	defer func() { _ = root.Close() }()
	return inspectSkillInRoot(root, "plane-cli", expected)
}

func inspectSkillInRoot(root *os.Root, name string, expected *skillassets.Bundle) (skillInstallState, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return skillInstallState{Status: "missing"}, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	sub, err := root.OpenRoot(name)
	if err != nil {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	defer func() { _ = sub.Close() }()

	metaInfo, err := sub.Lstat("skill-metadata.json")
	if err != nil || metaInfo.Mode()&os.ModeSymlink != 0 || !metaInfo.Mode().IsRegular() || metaInfo.Size() > 64<<10 {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	mf, err := sub.Open("skill-metadata.json")
	if err != nil {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	metaRaw, err := io.ReadAll(io.LimitReader(mf, 64<<10+1))
	_ = mf.Close()
	if err != nil || len(metaRaw) > 64<<10 {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	var installed skillassets.Metadata
	dec := json.NewDecoder(strings.NewReader(string(metaRaw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&installed) != nil || dec.Decode(new(any)) != io.EOF {
		return skillInstallState{Status: "unmanaged"}, nil
	}
	if installed.Origin != skillassets.DefaultOrigin || len(installed.FilesSHA256) == 0 || installed.ContentSHA256 == "" ||
		installed.ContentSHA256 != skillassets.ComputeContentSHA256(installed.FilesSHA256) {
		return skillInstallState{Status: "unmanaged"}, nil
	}

	diskHashes := map[string]string{}
	extraOrUnsafe := false
	walkErr := fs.WalkDir(sub.FS(), ".", func(rel string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			extraOrUnsafe = true
			return fs.SkipAll
		}
		if d.IsDir() {
			return nil
		}
		if rel == "skill-metadata.json" {
			return nil
		}
		if installed.FilesSHA256[rel] == "" {
			extraOrUnsafe = true
			return fs.SkipAll
		}
		f, err := sub.Open(rel)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
		_ = f.Close()
		if err != nil || len(data) > 1<<20 {
			return errors.New("skill file read failed")
		}
		sum := sha256.Sum256(data)
		diskHashes[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	// Verify disk integrity against installed manifest before comparing with expected bundle.
	integrityOK := !extraOrUnsafe && walkErr == nil && len(diskHashes) == len(installed.FilesSHA256)
	if integrityOK {
		for k, wantSHA := range installed.FilesSHA256 {
			if diskHashes[k] != wantSHA {
				integrityOK = false
				break
			}
		}
	}
	if !integrityOK {
		return skillInstallState{Status: "modified", Installed: &installed}, nil
	}

	if expected == nil {
		return skillInstallState{Status: "drift", Installed: &installed}, nil
	}
	matched := installed.Origin == expected.Metadata.Origin &&
		installed.CLIVersion == expected.Metadata.CLIVersion &&
		installed.SourceCommit == expected.Metadata.SourceCommit &&
		installed.Mode == expected.Metadata.Mode &&
		installed.ContentSHA256 == expected.Metadata.ContentSHA256 &&
		len(diskHashes) == len(expected.Metadata.FilesSHA256)
	if matched {
		for k, wantSHA := range expected.Metadata.FilesSHA256 {
			if diskHashes[k] != wantSHA {
				matched = false
				break
			}
		}
	}
	if !matched {
		return skillInstallState{Status: "drift", Installed: &installed}, nil
	}
	return skillInstallState{Status: "up_to_date", Installed: &installed}, nil
}

type skillDirOps struct {
	rename func(root *os.Root, oldname, newname string) error
}

var testSkillDirOps = skillDirOps{
	rename: func(root *os.Root, oldname, newname string) error {
		return root.Rename(oldname, newname)
	},
}

func writeSkillBundle(parent string, bundle *skillassets.Bundle, replace bool) error {
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	if err := checkNoSymlinkChain(parent); err != nil {
		return err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	if st, err := inspectSkillInRoot(root, "plane-cli", bundle); err != nil {
		return err
	} else if st.Status == "unmanaged" || st.Status == "modified" {
		return errors.New("refused modified or unmanaged destination")
	} else if st.Status != "missing" && !replace {
		return errors.New("destination already exists")
	}

	var nonce [6]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	tmpName := fmt.Sprintf(".plane-cli.tmp.%d-%x", os.Getpid(), nonce)
	if err := root.Mkdir(tmpName, 0o700); err != nil {
		return err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = root.RemoveAll(tmpName)
		}
	}()

	tmpRoot, err := root.OpenRoot(tmpName)
	if err != nil {
		return err
	}
	for _, item := range bundle.AllFiles() {
		if err := skillassets.ValidMemberPath(item.Path); err != nil {
			_ = tmpRoot.Close()
			return err
		}
		if dir := filepath.ToSlash(filepath.Dir(item.Path)); dir != "." {
			if err := tmpRoot.MkdirAll(dir, 0o755); err != nil {
				_ = tmpRoot.Close()
				return err
			}
		}
		f, err := tmpRoot.OpenFile(item.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			_ = tmpRoot.Close()
			return err
		}
		n, werr := f.Write(item.Data)
		serr := f.Sync()
		cerr := f.Close()
		if werr != nil || n != len(item.Data) || serr != nil || cerr != nil {
			_ = tmpRoot.Close()
			return errors.New("failed to write skill file")
		}
		checkFile, err := tmpRoot.Open(item.Path)
		if err != nil {
			_ = tmpRoot.Close()
			return err
		}
		written, rerr := io.ReadAll(checkFile)
		_ = checkFile.Close()
		sum := sha256.Sum256(written)
		if rerr != nil || hex.EncodeToString(sum[:]) != item.SHA256 {
			_ = tmpRoot.Close()
			return errors.New("written skill file digest mismatch")
		}
	}
	_ = tmpRoot.Close()
	if err := root.Chmod(tmpName, 0o755); err != nil {
		return err
	}

	if !replace {
		if _, err := root.Lstat("plane-cli"); !errors.Is(err, os.ErrNotExist) {
			return errors.New("destination appeared concurrently")
		}
		if err := root.Rename(tmpName, "plane-cli"); err != nil {
			return err
		}
		cleanupTmp = false
		return nil
	}

	bakName := fmt.Sprintf(".plane-cli.bak.%d-%x", os.Getpid(), nonce)
	if err := testSkillDirOps.rename(root, "plane-cli", bakName); err != nil {
		return err
	}
	if err := testSkillDirOps.rename(root, tmpName, "plane-cli"); err != nil {
		if rerr := testSkillDirOps.rename(root, bakName, "plane-cli"); rerr != nil {
			return fmt.Errorf("replace failed (%w); rollback from %s failed (%v)", err, bakName, rerr)
		}
		return fmt.Errorf("replace failed (%w); original directory restored", err)
	}
	cleanupTmp = false
	_ = root.RemoveAll(bakName)
	return nil
}

func skillHostDirs() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".agents", "skills"),
		filepath.Join(home, ".codex", "skills"),
		filepath.Join(home, ".claude", "skills"),
	}
}
