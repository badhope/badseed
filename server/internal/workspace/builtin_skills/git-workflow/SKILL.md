---
name: git-workflow
description: Git 协作工作流：用 git_read / git_write 查看状态、差异、分支对比、远程与 PR/MR 草稿，提交、fetch/pull/push 与创建草稿 PR/MR，保护用户改动。
---
# Git 工作流

1. **先看状态**：用 `git_read` 的 `status` 看当前分支、未提交改动与跟踪关系；不要假设工作区干净。
2. **看差异再动手**：用 `git_read` 的 `diff` 查看改动（新文件也会包含在差异里）；只暂存和提交与当前任务相关的文件，不要把无关改动一起提交。
3. **提交规范**：
   - 提交说明用简短祈使句，说明“改了什么/为什么”，例如 `修复登录页移动端溢出`、`补齐专项运行历史接口`；
   - 一次提交只做一件事；不要把密钥、`.env`、构建产物、大体积临时文件提交进去。
4. **分支与工作树**：
   - 需要隔离开发时再建分支或工作树（`git_write` 的 `branch_create` / `branch_switch` / `worktree_add`）；
   - 工作树位于 `.badseed/worktrees/<名称>`，分支为 `wt/<名称>`，完成后可用 `worktree_remove` 清理。
5. **远程同步与协作**：
   - 用 `git_read` 的 `remote_list` 查看远程与 provider 识别结果；没有远程时提示用户 `git remote add origin <仓库地址>`；
   - `git_write` 的 `fetch` 只更新远程引用（`--prune`），`pull` 只做 `--ff-only` 快进拉取；若提示分叉，不要强行合并，先用 `branch_diff` 查看差异并向用户说明，再手动合并或变基；
   - `push` 必须由用户看到推送摘要后人工确认；自动模式、策略放行或“全部允许”都不能绕过。只做普通推送，绝不强制推送；
   - 用 `git_read` 的 `branch_diff` 对比两个分支（提交、文件统计与差异），再生成 `pr_draft` 草稿；草稿只是文本，不会创建 PR/MR；
   - 用户明确确认后可用 `git_write` 的 `pr_create` 创建草稿 PR/MR（GitHub `gh` / GitLab `glab` / Gitee、GitCode API）；无凭据时按草稿里的指引配置 `gh auth login`、`glab auth login` 或环境变量令牌，绝不要求用户在聊天里粘贴密码，也不要把令牌写进文件。
6. **安全边界**：不要改写用户已有提交历史，不要执行 `reset --hard`、强制推送、删除分支等破坏性操作，除非用户明确要求并确认。
7. **汇报**：说明当前分支、提交哈希、提交说明、远程同步/推送结果和仍未提交的改动；没有提交或没有凭据时也要如实说明。