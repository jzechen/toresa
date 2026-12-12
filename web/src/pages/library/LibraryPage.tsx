/** 素材库占位页：源素材列表（选材触发改造）与全过程 trace 由后续票实现。 */
import { Link } from 'react-router-dom'

export default function LibraryPage() {
  return (
    <div className="page">
      <h2>素材库</h2>
      <div className="card placeholder-card">
        <p>
          已上架素材请见 <Link to="/lib/published">已上架网格</Link>。
        </p>
        <p>源素材列表与素材详情（全过程 trace）建设中。</p>
        <p className="dim">当前可先在「采集工作台」创建采集任务。</p>
      </div>
    </div>
  )
}
