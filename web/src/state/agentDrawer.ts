/**
 * AI 助手抽屉唤起事件（跨组件，与 agentSelection 同思路的自定义事件）。
 * 抽屉是 agent 的唯一交互形态（AppShell 持有开关状态），页面级「发给 agent」
 * 不再跳转 /agent 路由（该路由不存在），改为广播事件由壳层唤起抽屉。
 */
export const AGENT_DRAWER_OPEN_EVENT = 'toresa:agent-drawer-open'

/** 页面侧调用：唤起 AppShell 的 AI 助手抽屉（首次唤起会挂载抽屉组件）。 */
export function openAgentDrawer(): void {
  window.dispatchEvent(new Event(AGENT_DRAWER_OPEN_EVENT))
}
