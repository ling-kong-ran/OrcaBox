export const kinds = {skill: '技能', mcp: 'MCP', rule: '团队规则', plugin: 'Orca 插件', role: '自定义智能体', command: '快捷指令'}
export const documentScope = '安装时同步到所有支持的助手，包括未随包安装的助手。同名文件先备份再覆盖。'
export const documents = {
  rule: {
    title: '规则内容', file: 'AGENTS.md、CLAUDE.md 或文本文件',
    help: '仅更新用户级规则，项目文件保持不变。',
    example: '默认用中文回答，提交修改前先运行测试。'
  },
  role: {
    title: '职责与工作方式', file: 'Markdown、TOML、JSON 或带文件头的 YAML',
    help: '在支持子智能体的助手中直接委派，其他支持技能的助手可从技能列表调用。',
    example: '你是代码审查员。按风险列出问题，说明复现步骤和修复建议。'
  },
  command: {
    title: '指令内容', file: 'Markdown、文本、TOML、JSON 或带文件头的 YAML',
    help: '通过 /调用名 或技能列表使用。可用 $ARGUMENTS 代入输入。',
    example: '请将 $ARGUMENTS 整理成会议纪要，列出决定、负责人和截止时间。'
  }
}
export const isDocument = item => Object.hasOwn(documents, item.kind)
