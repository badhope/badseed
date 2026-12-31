package api

import (
	"strings"
	"sync"
)

// workflowTemplateEntry 是模板库返回给前端/API 的条目；Document 与导出文件同构。
type workflowTemplateEntry struct {
	Key      string           `json:"key"`
	Title    string           `json:"title"`
	Tagline  string           `json:"tagline"`
	Meta     string           `json:"meta"`
	Category string           `json:"category"`
	Setup    string           `json:"setup,omitempty"`
	Icon     string           `json:"icon,omitempty"`
	Featured bool             `json:"featured,omitempty"`
	Document workflowDocument `json:"document"`
}

type workflowTemplateDef struct {
	Key      string
	Tagline  string
	Meta     string
	Category string
	Setup    string
	Icon     string
	Featured bool
	YAML     string
}

// 内置模板全部使用与 JSON/YAML 导出相同的 badseed.workflow/v1 文档格式，
// 加载后直接走导入时的同一套校验，不另写一份模板校验逻辑。
var workflowTemplateDefs = []workflowTemplateDef{
	{
		Key: "weekly-report", Tagline: "两路并行整理素材与风险，再合并成一份可直接发送的周报。",
		Meta: "并行分支 · 重试 · 输出 Schema", Category: "reporting", Icon: "file", Featured: true,
		YAML: `format: badseed.workflow
version: 1
name: 周报生产线
description: 把本周的工作记录整理成一份结构清晰的周报
schedule: weekly
hour: 17
minute: 0
timezone: Asia/Shanghai
enabled: false
max_parallel: 2
input_schema:
  type: object
  properties:
    topic:
      type: string
      description: 本周主题
    notes:
      type: string
      description: 零散的工作记录
  required: [topic]
steps:
  - id: gather
    name: 整理素材
    depends_on: []
    retry: 1
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON），整理本周完成事项、关键数据和待解决问题，只输出 JSON：{"summary":"一段摘要","highlights":["要点"]}。
    output_schema:
      type: object
      properties:
        summary:
          type: string
        highlights:
          type: array
          items:
            type: string
      required: [summary]
  - id: check
    name: 风险与待办
    depends_on: []
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON），检查其中的风险、遗漏和下周待办，输出清晰列表。
  - id: merge
    name: 汇总成稿
    depends_on: [gather, check]
    retry: 1
    timeout_seconds: 300
    prompt: |
      合并 {{steps.gather.output}} 与 {{steps.check.output}}，写成一份可直接发送的周报：先给摘要，再列重点进展、风险与下周计划。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "daily-brief", Tagline: "并行收集事实与观察角度，再合成一份 300 字以内的简报。",
		Meta: "每日定时 · 默认暂停 · 并行合并", Category: "reporting", Icon: "list", Featured: true,
		YAML: `format: badseed.workflow
version: 1
name: 每日简报
description: 围绕一个主题整理当天的事实、观察与简报
schedule: daily
hour: 8
minute: 30
timezone: Asia/Shanghai
enabled: false
max_parallel: 2
input_schema:
  type: object
  properties:
    topic:
      type: string
      description: 今天想关注的主题
  required: [topic]
steps:
  - id: facts
    name: 收集事实
    depends_on: []
    retry: 1
    timeout_seconds: 300
    prompt: |
      围绕 {{input}} 整理 5–8 条关键事实，标注每条的时间与来源，不要编造。
  - id: angles
    name: 提炼视角
    depends_on: []
    timeout_seconds: 300
    prompt: |
      围绕 {{input}} 提出 3 个值得继续追踪的问题或观察角度。
  - id: brief
    name: 生成简报
    depends_on: [facts, angles]
    timeout_seconds: 300
    prompt: |
      把 {{steps.facts.output}} 与 {{steps.angles.output}} 合成一份 300 字以内的中文简报，先给结论，再列事实与后续观察。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "review-publish", Tagline: "先起草和审阅，关键一步停下来等你确认，再输出终稿。",
		Meta: "人工确认 · 串行步骤", Category: "writing", Icon: "shield", Featured: true,
		YAML: `format: badseed.workflow
version: 1
name: 审稿定稿
description: 起草、审阅并在确认后输出终稿
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: draft
    name: 起草初稿
    depends_on: []
    retry: 1
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}} 写一份 600–900 字的初稿，观点清晰，并有具体例子。
  - id: review
    name: 审阅意见
    depends_on: [draft]
    timeout_seconds: 300
    prompt: |
      审阅 {{steps.draft.output}}，列出事实风险、结构问题和可执行的修改建议。
  - id: final
    name: 修订定稿
    depends_on: [review]
    approval_before: true
    retry: 1
    timeout_seconds: 300
    prompt: |
      根据审阅意见 {{steps.review.output}} 修订初稿，输出最终版本。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "material-organize", Tagline: "把零散资料清洗归类、提炼证据，再整理成一份可直接使用的资料卡。",
		Meta: "启动输入 Schema · 输出 Schema", Category: "research", Icon: "search", Featured: true,
		Setup: "把原始资料粘贴为 JSON 输入；也可以先只填资料正文，系统会提示按 Schema 补齐。",
		YAML: `format: badseed.workflow
version: 1
name: 资料整理
description: 清洗零散资料，提炼主题与证据，整理成结构化资料卡
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    material:
      type: string
      description: 原始资料正文
    goal:
      type: string
      description: 整理后要解决的问题
  required: [material]
steps:
  - id: collect
    name: 清洗与归类
    depends_on: []
    timeout_seconds: 300
    prompt: |
      阅读启动输入 {{input}} 中的资料，清理重复与无关内容，按主题分成若干组，保留可追溯的原文线索。输出结构化要点清单。
  - id: extract
    name: 提炼主题与证据
    depends_on: [collect]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.collect.output}}，提炼核心主题、关键事实与证据，找出相互矛盾和仍缺失的信息。只输出 JSON：{"summary":"一段核心结论","key_points":["要点"],"gaps":["待补信息"]}。
    output_schema:
      type: object
      properties:
        summary:
          type: string
        key_points:
          type: array
          items:
            type: string
        gaps:
          type: array
          items:
            type: string
      required: [summary, key_points]
  - id: brief
    name: 整理资料卡
    depends_on: [extract]
    timeout_seconds: 300
    prompt: |
      把 {{steps.extract.output}} 与 {{steps.collect.output}} 整理成一份资料卡：结论摘要、关键要点、证据与来源、待补信息、下一步阅读建议。语言简洁，适合直接转发或归档。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "backup-check", Tagline: "只读清点备份、检查完整性并生成巡检报告，异常时给出处理建议。",
		Meta: "每周一 09:00 · 默认暂停 · 只读检查", Category: "automation", Icon: "clock", Featured: true,
		Setup: "首次使用先在运行框填入备份目录（可点「填入示例」），确认路径无误后再开启定时。",
		YAML: `format: badseed.workflow
version: 1
name: 定时备份检查
description: 定时只读检查备份目录，验证最新备份完整性并输出巡检报告
schedule: weekly
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: false
max_parallel: 2
input_schema:
  type: object
  properties:
    path:
      type: string
      description: 备份目录路径
    retention_days:
      type: integer
      description: 期望保留天数
  required: [path]
steps:
  - id: inventory
    name: 清点备份文件
    depends_on: []
    plan_only: true
    timeout_seconds: 600
    prompt: |
      只读检查启动输入 {{input}} 指定的备份目录：列出最新备份文件、大小、修改时间和近几次备份的间隔。不要修改、移动或删除任何文件；目录不存在或为空时明确说明。
  - id: verify
    name: 校验完整性与保留期
    depends_on: [inventory]
    plan_only: true
    timeout_seconds: 600
    prompt: |
      根据 {{steps.inventory.output}} 与启动输入 {{input}}，检查空文件、疑似截断、校验文件缺失和超出保留期的备份。不要改动文件。只输出 JSON：{"healthy":true,"latest":"最新备份文件名","issues":["发现的问题"]}。
    output_schema:
      type: object
      properties:
        healthy:
          type: boolean
        latest:
          type: string
        issues:
          type: array
          items:
            type: string
      required: [healthy, issues]
  - id: report
    name: 生成巡检报告
    depends_on: [verify]
    timeout_seconds: 300
    prompt: |
      把 {{steps.inventory.output}} 与 {{steps.verify.output}} 汇总成一份备份巡检报告：结论（正常/需处理）、最新备份、发现的问题、建议处理步骤。若一切正常，也请列出下次建议检查的重点。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "rss-summary", Tagline: "筛选订阅源的新条目、归类主题，再输出一份可快速扫读的订阅摘要。",
		Meta: "推荐 RSS 触发 · 3 步汇总", Category: "automation", Icon: "rss", Featured: true,
		Setup: "保存后在编辑页勾选 RSS 订阅源作为触发；手动运行时可把条目列表粘贴为启动输入。",
		YAML: `format: badseed.workflow
version: 1
name: RSS 汇总
description: 筛选 RSS 新条目，按主题归类并生成订阅摘要
schedule: none
hour: 8
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: filter
    name: 筛选新条目
    depends_on: []
    timeout_seconds: 300
    prompt: |
      启动输入是 RSS 新条目或订阅更新内容：{{input}}。请去掉重复、广告和无关条目，保留值得阅读的 5–10 条，标明来源与链接（若输入中有）。如果输入为空，请直接说明没有新条目并结束，不要编造。
  - id: themes
    name: 按主题归类
    depends_on: [filter]
    timeout_seconds: 300
    prompt: |
      把 {{steps.filter.output}} 中的条目按 2–4 个主题归类，指出每条最重要的信息，以及不同来源之间是否互相印证或冲突。
  - id: digest
    name: 生成订阅摘要
    depends_on: [themes]
    timeout_seconds: 300
    prompt: |
      根据 {{steps.themes.output}} 写一份 400 字以内的订阅摘要：先给一句总览，再按主题列出值得读的内容与推荐理由，末尾给出值得继续追踪的线索。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "web-change-notice", Tagline: "判断网页变化是否重要、影响多大，再生成一段可直接发送的变更通知。",
		Meta: "推荐网页监控触发 · 输出 Schema", Category: "automation", Icon: "globe", Featured: true,
		Setup: "保存后勾选网页监控作为触发；手动运行时把变更前后的差异或页面摘要粘贴为输入。",
		YAML: `format: badseed.workflow
version: 1
name: 网页变更通知
description: 评估网页变更的重要程度与影响范围，生成分级通知文案
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: assess
    name: 评估变更影响
    depends_on: []
    timeout_seconds: 300
    prompt: |
      启动输入是网页监控捕获到的变更内容：{{input}}。判断这次变化是否重要、属于什么级别、影响哪些信息或决策。只输出 JSON：{"important":true,"severity":"low","summary":"一句话说明变化"}，severity 只能是 low、medium 或 high。
    output_schema:
      type: object
      properties:
        important:
          type: boolean
        severity:
          type: string
          enum: [low, medium, high]
        summary:
          type: string
      required: [important, severity, summary]
  - id: notice
    name: 生成通知文案
    depends_on: [assess]
    timeout_seconds: 300
    prompt: |
      根据评估结果 {{steps.assess.output}} 和原始变化 {{input}} 生成通知：如果 important 为 true，写清标题、变化要点、影响范围和需要采取的行动；如果不重要，只写一句「无重要变化」并说明原因。不要夸大，不要编造输入里没有的信息。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "meeting-notes", Tagline: "从会议记录中提取结论、行动项与负责人，整理成可直接分发的会议纪要。",
		Meta: "输出 Schema · 行动项清单", Category: "reporting", Icon: "notes", Featured: true,
		YAML: `format: badseed.workflow
version: 1
name: 会议纪要
description: 提取会议结论与行动项，生成结构化会议纪要
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: decisions
    name: 提取结论与分歧
    depends_on: []
    timeout_seconds: 300
    prompt: |
      阅读会议记录 {{input}}，提取已达成的结论、仍存在的分歧和待确认问题。按议题分组，保留关键依据与反对意见，不要自行补充会议中没有的结论。
  - id: actions
    name: 整理行动项
    depends_on: [decisions]
    timeout_seconds: 300
    prompt: |
      根据会议记录 {{input}} 与已提取的结论 {{steps.decisions.output}} 整理行动项。只输出 JSON：{"actions":[{"owner":"负责人","task":"具体行动","deadline":"截止时间或待定"}]}。没有明确负责人的写「待定」。
    output_schema:
      type: object
      properties:
        actions:
          type: array
          items:
            type: object
            properties:
              owner:
                type: string
              task:
                type: string
              deadline:
                type: string
            required: [task]
      required: [actions]
  - id: minutes
    name: 生成会议纪要
    depends_on: [decisions, actions]
    timeout_seconds: 300
    prompt: |
      整合 {{steps.decisions.output}} 与 {{steps.actions.output}}，写一份可直接分发的会议纪要：会议主题与结论、分议题要点、行动项表格（负责人/事项/截止时间）、待确认问题。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "content-angles", Tagline: "并行分析受众与选题角度，再合成一份可直接开写的选题策划。",
		Meta: "并行分支 · 3 步选题策划", Category: "writing", Icon: "sparkles",
		YAML: `format: badseed.workflow
version: 1
name: 内容选题策划
description: 围绕主题分析受众与切入角度，输出选题清单与写作提纲
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    topic:
      type: string
      description: 想写的主题
    platform:
      type: string
      description: 发布平台或受众
  required: [topic]
steps:
  - id: audience
    name: 明确受众与目标
    depends_on: []
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON），明确目标读者、他们最想解决的问题、阅读场景，以及这篇内容希望带来的行动。
  - id: angles
    name: 提炼选题角度
    depends_on: []
    timeout_seconds: 300
    prompt: |
      围绕启动输入 {{input}}（JSON）中的主题，提出 5 个差异化选题角度，说明每个角度的核心观点、可用案例和为什么值得写。
  - id: plan
    name: 生成选题方案
    depends_on: [audience, angles]
    timeout_seconds: 300
    prompt: |
      结合 {{steps.audience.output}} 与 {{steps.angles.output}}，选出最值得先写的 3 个选题，给出标题、开头钩子、三段式提纲和结尾行动建议，按优先级排序。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "polish", Tagline: "先做结构与表达审阅，再在保留原意的前提下精修改写。",
		Meta: "2 步精修 · 保留原意", Category: "writing", Icon: "file", Setup: "把需要润色的文章粘贴为启动输入，可附上目标读者或字数要求。",
		YAML: `format: badseed.workflow
version: 1
name: 长文改写润色
description: 审阅结构与表达，在保留原意的前提下改写定稿
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: critique
    name: 结构与表达审阅
    depends_on: []
    timeout_seconds: 300
    prompt: |
      阅读原文 {{input}}，列出：核心观点是否清楚、结构哪里松散、重复或空泛的表达、需要保留的原意与事实。给出具体到段落的修改建议，不要直接改写全文。
  - id: rewrite
    name: 精修改写
    depends_on: [critique]
    timeout_seconds: 300
    prompt: |
      根据审阅意见 {{steps.critique.output}} 改写原文 {{input}}：保留事实、数字与原意，删去空话，让结构更顺、语言更自然，输出完整定稿。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "email-reply", Tagline: "先梳理来信意图与诉求，确认后再起草一封得体、可直接发送的回复。",
		Meta: "人工确认 · 意图 Schema", Category: "writing", Icon: "mail",
		YAML: `format: badseed.workflow
version: 1
name: 邮件回复草拟
description: 梳理来信意图与诉求，起草得体的回复邮件
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
steps:
  - id: extract
    name: 梳理来函意图
    depends_on: []
    timeout_seconds: 300
    prompt: |
      阅读来信 {{input}}，梳理对方的身份、核心诉求、需要回答的问题和语气线索。只输出 JSON：{"intent":"核心意图","asks":["具体诉求"],"tone":"建议回复语气"}。
    output_schema:
      type: object
      properties:
        intent:
          type: string
        asks:
          type: array
          items:
            type: string
        tone:
          type: string
      required: [intent, asks]
  - id: draft
    name: 起草回复邮件
    depends_on: [extract]
    approval_before: true
    timeout_seconds: 300
    prompt: |
      根据 {{steps.extract.output}} 与原始来信 {{input}} 起草回复邮件：包含主题、称呼、逐条回应诉求的正文、下一步安排和礼貌结尾。不要承诺没有依据的时间或条件，语气自然专业。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "study-plan", Tagline: "评估目标与基础，拆成每周可执行计划，再生成检查清单。",
		Meta: "输入 Schema · 周计划 Schema", Category: "learning", Icon: "book",
		YAML: `format: badseed.workflow
version: 1
name: 学习复习计划
description: 根据目标与可用时间拆解学习计划，输出周计划与检查清单
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    subject:
      type: string
      description: 学习主题
    level:
      type: string
      description: 当前基础
    weeks:
      type: integer
      description: 计划周数
    hours_per_week:
      type: integer
      description: 每周可用小时数
  required: [subject]
steps:
  - id: diagnose
    name: 评估目标与基础
    depends_on: []
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON），明确学习目标、当前基础、主要难点与最容易放弃的环节，给出适合的学习节奏建议。
  - id: schedule
    name: 拆解周计划
    depends_on: [diagnose]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.diagnose.output}} 与启动输入 {{input}} 制定周计划。只输出 JSON：{"weeks":[{"week":1,"goal":"本周目标","tasks":["任务"]}]}。周数不超过输入中的 weeks，未提供时按 4 周安排。
    output_schema:
      type: object
      properties:
        weeks:
          type: array
          items:
            type: object
            properties:
              week:
                type: integer
              goal:
                type: string
              tasks:
                type: array
                items:
                  type: string
            required: [week, goal]
      required: [weeks]
  - id: checklist
    name: 生成检查清单
    depends_on: [schedule]
    timeout_seconds: 300
    prompt: |
      根据 {{steps.schedule.output}} 输出一份可打印的每周检查清单：每周目标、具体任务、复盘问题和进度标记方式。保持简洁，避免堆砌资料。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "lesson-plan", Tagline: "从课标与学情出发，生成一节完整教案、课堂提问与板书设计。",
		Meta: "教学场景 · 教案 Schema · 学情适配", Category: "teaching", Icon: "book", Featured: true,
		Setup: "填写课题、年级、课时与课标要求；可补充班级学情，系统会按课时结构展开教案。",
		YAML: `format: badseed.workflow
version: 1
name: 备课与教案
description: 根据课题、课标要求与班级学情生成可上课的教案
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    topic:
      type: string
      description: 课题名称
    grade:
      type: string
      description: 年级与学科
    duration:
      type: integer
      description: 课时长度（分钟）
    standard:
      type: string
      description: 课标要求或教学目标
    student_profile:
      type: string
      description: 班级学情（可选）
  required: [topic, grade]
steps:
  - id: analyze
    name: 拆解教学目标
    depends_on: []
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON），明确本节课的核心目标、重难点、学生容易卡住的地方与可评价的学习表现。只依据输入信息推断，不编造教材页码或政策条文。
  - id: design
    name: 设计教学流程
    depends_on: [analyze]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.analyze.output}} 与启动输入 {{input}} 设计教学流程，只输出 JSON：{"title":"课题","objectives":["目标"],"key_points":["重点"],"difficulties":["难点"],"stages":[{"name":"环节","minutes":10,"teacher":"教师活动","student":"学生活动","assessment":"评价方式"}],"board":"板书设计","homework":"分层作业"}。各环节分钟数之和应等于 duration；未提供 duration 时按 45 分钟。
    output_schema:
      type: object
      properties:
        title:
          type: string
        objectives:
          type: array
          items:
            type: string
        stages:
          type: array
          items:
            type: object
            properties:
              name:
                type: string
              minutes:
                type: integer
              teacher:
                type: string
              student:
                type: string
              assessment:
                type: string
            required: [name, minutes]
      required: [title, objectives, stages]
  - id: polish
    name: 生成课堂执行稿
    depends_on: [design]
    timeout_seconds: 300
    prompt: |
      把 {{steps.design.output}} 整理成教师可直接照着上课的教案：先列目标与重难点，再按环节写清时间、教师话术、学生活动与评价，补 3 个课堂追问和 2 个分层作业选项。不要输出 JSON，不要堆砌理论。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "exam-review", Tagline: "从错题分布定位薄弱点，生成一节讲评课与针对性巩固练习。",
		Meta: "教学场景 · 错因归类 · 讲评课", Category: "teaching", Icon: "list",
		Setup: "填写考试名称、学科和班级错题情况；可粘贴题目失分率或典型错误，系统会按「讲评—变式—跟进」展开。",
		YAML: `format: badseed.workflow
version: 1
name: 试卷讲评
description: 根据考试错题情况设计讲评课与巩固练习
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    exam:
      type: string
      description: 考试名称与学科
    mistakes:
      type: string
      description: 错题题号、失分率或典型错误
    duration:
      type: integer
      description: 讲评课时长（分钟）
  required: [exam, mistakes]
steps:
  - id: diagnose
    name: 归类错因与优先级
    depends_on: []
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON）分析错题：按知识性、方法性、审题与计算习惯归类，指出最值得课堂集中讲评的 2–3 个共性问题，并说明理由。数据不足时明确说明假设。
  - id: plan
    name: 设计讲评课
    depends_on: [diagnose]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.diagnose.output}} 与启动输入 {{input}} 设计讲评课流程，只输出 JSON：{"focus":["共性问题"],"stages":[{"name":"环节","minutes":10,"activity":"师生活动"}],"variants":[{"based_on":"原题","prompt":"变式题","answer":"答案与评分点"}],"follow_up":["课后跟进"]}。课时总分钟数按 duration，未提供时按 45 分钟。
    output_schema:
      type: object
      properties:
        focus:
          type: array
          items:
            type: string
        stages:
          type: array
          items:
            type: object
            properties:
              name:
                type: string
              minutes:
                type: integer
              activity:
                type: string
            required: [name, minutes, activity]
        variants:
          type: array
          items:
            type: object
            properties:
              based_on:
                type: string
              prompt:
                type: string
              answer:
                type: string
            required: [prompt, answer]
      required: [focus, stages, variants]
  - id: handout
    name: 生成讲评课执行稿
    depends_on: [plan]
    timeout_seconds: 300
    prompt: |
      把 {{steps.plan.output}} 写成教师可直接使用的讲评课稿：开场用数据说明问题，按环节写清提问、学生活动与小结，逐题给出变式题和答案要点，最后列出 3 项课后跟进。语言简洁，避免空泛鼓励。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "mistake-coach", Tagline: "把零散错题变成可执行的巩固计划，配变式练习和复盘节奏。",
		Meta: "教学场景 · 错因分析 · 变式练习", Category: "teaching", Icon: "shield",
		Setup: "粘贴学生错题、答案与大致错因；适合课后个别辅导或班级错题整理。",
		YAML: `format: badseed.workflow
version: 1
name: 错题巩固教练
description: 把错题归类成可执行的巩固计划与变式练习
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    subject:
      type: string
      description: 学科与年级
    mistakes:
      type: string
      description: 错题原文、学生答案与错因线索
    days:
      type: integer
      description: 巩固周期（天）
  required: [subject, mistakes]
steps:
  - id: classify
    name: 归类错因
    depends_on: []
    timeout_seconds: 300
    prompt: |
      阅读启动输入 {{input}}（JSON）中的错题，判断每道题的主要错因（概念不清、方法不会、审题遗漏、计算失误等），不能确定的标注「待确认」，并给出需要回看的知识点。
  - id: practice
    name: 生成变式与巩固计划
    depends_on: [classify]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.classify.output}} 与启动输入 {{input}} 制定巩固计划，只输出 JSON：{"diagnosis":[{"mistake":"错题要点","cause":"错因","review":"回看知识点"}],"drills":[{"goal":"训练目标","question":"变式题","answer":"答案与解析"}],"plan":[{"day":1,"task":"任务","check":"验收方式"}]}。巩固周期按 days，未提供时按 7 天。
    output_schema:
      type: object
      properties:
        diagnosis:
          type: array
          items:
            type: object
            properties:
              mistake:
                type: string
              cause:
                type: string
              review:
                type: string
            required: [mistake, cause]
        drills:
          type: array
          items:
            type: object
            properties:
              goal:
                type: string
              question:
                type: string
              answer:
                type: string
            required: [question, answer]
      required: [diagnosis, drills]
  - id: coach
    name: 生成辅导建议
    depends_on: [practice]
    timeout_seconds: 300
    prompt: |
      根据 {{steps.practice.output}} 写一份给学生和家长的简明反馈：先肯定已掌握的部分，再说明最关键的 2 个改进点，按天列出可执行任务与自检方式。不要贴出整份答案，保留学生先独立做的空间。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "class-analysis", Tagline: "从成绩表提炼班级共性问题与分层教学建议，不编造数据。",
		Meta: "教学场景 · 成绩分析 · 分层建议", Category: "teaching", Icon: "file",
		Setup: "把成绩表（CSV/表格文本）粘贴到 score_table，或先上传到资料库再引用；缺失字段会明确标注，不会补造。",
		YAML: `format: badseed.workflow
version: 1
name: 班级成绩分析
description: 基于真实成绩数据生成班级分析与教学改进建议
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    grade:
      type: string
      description: 年级与学科
    score_table:
      type: string
      description: 成绩表文本（建议 CSV，含题号或总分）
    focus:
      type: string
      description: 想重点分析的问题（可选）
  required: [grade, score_table]
steps:
  - id: stats
    name: 统计与校验
    depends_on: []
    timeout_seconds: 300
    prompt: |
      只根据启动输入 {{input}}（JSON）里的 score_table 做统计，不编造任何分数或人数。先检查数据是否完整，列出样本数、缺考/缺失与异常值，再计算可得的总分/均分/及格率/优秀率或各题得分率。只输出 JSON：{"sample_size":0,"missing":"缺失说明","metrics":{"均分":0,"及格率":"","优秀率":""},"item_rates":[{"item":"题号或维度","rate":"得分率","note":"说明"}],"limits":["统计限制"]}；无法计算的指标省略，不要填假数。
    output_schema:
      type: object
      properties:
        sample_size:
          type: integer
        metrics:
          type: object
        item_rates:
          type: array
          items:
            type: object
      required: [sample_size, metrics]
  - id: analyze
    name: 归因与分层建议
    depends_on: [stats]
    timeout_seconds: 300
    prompt: |
      基于 {{steps.stats.output}} 与启动输入 {{input}} 写班级成绩分析：先列 3–5 条有数据支撑的结论，再按基础层/提升层/拔高层给出可操作的教学建议和下一次检查方式。每个数字必须能追溯到统计结果，数据不足时直接说明，不要猜测。
  - id: communicate
    name: 生成可发送版本
    depends_on: [analyze]
    timeout_seconds: 300
    prompt: |
      把 {{steps.analyze.output}} 整理成两版：一版给教研组（数据、归因、改进措施与复测计划），一版给家长（整体情况、共同问题、家庭可配合的 3 件事）。避免公开任何学生个人分数排名。
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
	{
		Key: "code-review", Tagline: "只读分析代码变更，检查兼容性、安全与测试缺口，输出分级审查意见。",
		Meta: "只读规划 · 审查 Schema", Category: "engineering", Icon: "code", Setup: "把 git diff、变更文件列表或 PR 描述粘贴为 JSON 输入；所有步骤只读，不会改动代码。",
		YAML: `format: badseed.workflow
version: 1
name: 代码变更审查
description: 只读分析代码变更与风险，输出结构化审查意见
schedule: none
hour: 9
minute: 0
timezone: Asia/Shanghai
enabled: true
max_parallel: 2
input_schema:
  type: object
  properties:
    diff:
      type: string
      description: 代码 diff 或变更摘要
    context:
      type: string
      description: 需求背景或相关文件说明
  required: [diff]
steps:
  - id: overview
    name: 变更概要
    depends_on: []
    plan_only: true
    timeout_seconds: 300
    prompt: |
      根据启动输入 {{input}}（JSON）中的 diff 与背景，概述改动范围、影响模块、关键设计选择与缺失的上下文。只读分析，不要修改任何文件。
  - id: risks
    name: 风险检查
    depends_on: [overview]
    plan_only: true
    timeout_seconds: 300
    prompt: |
      结合 {{steps.overview.output}} 与启动输入 {{input}}，检查兼容性、边界条件、安全、并发和测试缺口，按严重级别列出发现的问题并引用具体文件或片段。只读分析，不要修改文件，也不要臆测未给出的代码。
  - id: review
    name: 输出审查意见
    depends_on: [risks]
    plan_only: true
    timeout_seconds: 300
    prompt: |
      整合 {{steps.overview.output}} 与 {{steps.risks.output}}，输出最终审查结论。只输出 JSON：{"verdict":"comment","summary":"结论摘要","findings":[{"severity":"medium","file":"文件","issue":"问题","suggestion":"建议"}]}，verdict 只能是 approve、comment 或 request_changes，severity 只能是 high、medium 或 low。
    output_schema:
      type: object
      properties:
        verdict:
          type: string
          enum: [approve, comment, request_changes]
        summary:
          type: string
        findings:
          type: array
          items:
            type: object
            properties:
              severity:
                type: string
                enum: [high, medium, low]
              file:
                type: string
              issue:
                type: string
              suggestion:
                type: string
            required: [severity, file, issue]
      required: [verdict, summary, findings]
triggers:
  webhook_enabled: false
  trigger_on_task_done: false
`,
	},
}

var (
	workflowTemplateOnce sync.Once
	workflowTemplateList []workflowTemplateEntry
)

func mustTemplateDocument(raw string) workflowDocument {
	doc, err := decodeWorkflowDocument(raw, "yaml")
	if err != nil {
		panic("内置工作流模板无效：" + err.Error())
	}
	return doc
}

func workflowTemplateCatalog() []workflowTemplateEntry {
	workflowTemplateOnce.Do(func() {
		workflowTemplateList = make([]workflowTemplateEntry, 0, len(workflowTemplateDefs))
		for _, def := range workflowTemplateDefs {
			doc := mustTemplateDocument(def.YAML)
			workflowTemplateList = append(workflowTemplateList, workflowTemplateEntry{
				Key:      def.Key,
				Title:    doc.Name,
				Tagline:  def.Tagline,
				Meta:     def.Meta,
				Category: def.Category,
				Setup:    def.Setup,
				Icon:     def.Icon,
				Featured: def.Featured,
				Document: doc,
			})
		}
	})
	return workflowTemplateList
}

func findWorkflowTemplate(key string) (workflowTemplateEntry, bool) {
	key = strings.TrimSpace(key)
	for _, tpl := range workflowTemplateCatalog() {
		if tpl.Key == key {
			return tpl, true
		}
	}
	return workflowTemplateEntry{}, false
}
