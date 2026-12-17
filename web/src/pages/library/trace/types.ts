/** 溯源页页签定义（票 #113 起骨架；流程日志内容为 #116 实现） */
export const TRACE_TABS = ['overview', 'source', 'caption', 'variants', 'log'] as const
export type TraceTab = (typeof TRACE_TABS)[number]
