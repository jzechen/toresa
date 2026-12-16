/**
 * Markdown 渲染（AI 助手回复气泡用，票：前端精修）：
 * react-markdown + remark-gfm（表格/删除线/任务列表），默认不渲染原始 HTML
 * （无 rehype-raw，助手输出里的 <script> 等按纯文本对待，天然防注入）。
 * 语法高亮暂未引入（bundle 权衡），代码块仅做底色样式，见 styles.css `.md-content`。
 */
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export function Markdown({ content }: { content: string }) {
  return (
    <div className="md-content" data-testid="markdown-content">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{content}</ReactMarkdown>
    </div>
  )
}
