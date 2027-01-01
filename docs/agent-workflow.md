## 仓库变更的完成条件

- 所有仓库变更都要通过 Pull Request（PR）合并到约定的目标分支，包括代码、配置、文档、AGENTS.md 和未关联 Ticket 的直接修改。涉及多个仓库时，逐仓提交 PR 并核验合并结果。
- 验证改动后推送工作分支并创建 PR。按仓库要求完成检查和评审，在授权范围内合并。回读远端，确认 PR 已合并、目标分支正确且包含本次成果，向用户报告 PR 链接、目标分支和合并提交。有 Ticket 时同步回写证据。
- 本地提交、推送、创建 PR 或检查通过都只是中间进度。权限、评审、冲突或检查阻止合并时，明确报告未合并、阻碍和下一步。不得绕过门禁或把未合并的工作标为完成。

## 写入前和异常时
普通查票直接用 brief。准备变更时按 .wumode/project.yaml 核对身份，用同一来源、项目和会话查 status、overview、history 及关联 context。设备不明时查 projects --access-read-only，按 use_device_flag 选择已授权设备。禁止拒绝后换身份。离线时先诊断，未核实的版本或授权不得冒充有效。

涉及产品取舍时核对当前发布的愿景与宪章，先 memory status 再 memory local-charter，对照树莓派 5 本地 main 和生效索引。涉及跨项目接口时另核对所属项目和授权。

仅用户要求创建项目时检查 project_create 与 workspace_scopes 中的 project:create，按 wumode guide access 和项目 Skill 调用 manage create_project，另核对新项目权限。
