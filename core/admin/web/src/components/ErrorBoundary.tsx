import { Component, type ErrorInfo, type ReactNode } from 'react'

type Props = {
  children: ReactNode
  /** 出错区域名称，例如「页面」「控制台」 */
  scope?: string
  /** 值变化时自动清除错误状态（例如路由切换） */
  resetKey?: string
}

type State = {
  error: Error | null
  componentStack: string
}

/**
 * 渲染异常兜底。
 *
 * 没有它，任何一个页面组件抛错都会让整棵 React 树卸载 —— 用户看到的是一张纯白页面，
 * 控制台里才有一行 TypeError。有了它，出错的只是当前页面区域，错误信息直接显示在页面上，
 * 侧边栏仍然可用，用户能切到别的页面，也能把真实错误反馈回来。
 */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null, componentStack: '' }

  static getDerivedStateFromError(error: Error): Partial<State> {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    this.setState({ componentStack: info.componentStack || '' })
    // 保留原始错误日志，便于开发者工具里定位
    console.error('[ErrorBoundary] 渲染异常:', error, info.componentStack)
  }

  componentDidUpdate(prev: Props) {
    if (this.state.error && prev.resetKey !== this.props.resetKey) {
      this.setState({ error: null, componentStack: '' })
    }
  }

  private reset = () => {
    this.setState({ error: null, componentStack: '' })
  }

  private reload = () => {
    window.location.reload()
  }

  private copy = () => {
    const { error, componentStack } = this.state
    const text = [error?.stack || String(error), componentStack].filter(Boolean).join('\n\n')
    const fallback = () => window.prompt('复制下面的错误信息：', text)
    if (navigator.clipboard?.writeText) {
      navigator.clipboard.writeText(text).catch(fallback)
      return
    }
    fallback()
  }

  render() {
    const { error, componentStack } = this.state
    if (!error) return this.props.children

    const scope = this.props.scope || '页面'
    return (
      <div className="error-boundary panel">
        <div className="panel-head">
          <h2>{scope}渲染异常</h2>
        </div>
        <div className="panel-body">
          <p className="err error-boundary-message">{error.message || String(error)}</p>
          <p className="empty-hint">
            这一块内容没能渲染出来，其它菜单仍然可用。多半是接口返回的数据结构和页面预期不一致；
            点「重试」会重新渲染，点「刷新页面」会重新加载整个控制台。
          </p>
          <details className="error-boundary-detail">
            <summary>技术细节（反馈问题时可粘贴）</summary>
            <pre>{[error.stack || '', componentStack].filter(Boolean).join('\n')}</pre>
          </details>
          <p className="error-boundary-actions">
            <button type="button" className="btn btn-primary btn-sm" onClick={this.reset}>
              重试
            </button>
            <button type="button" className="btn btn-ghost btn-sm" onClick={this.reload}>
              刷新页面
            </button>
            <button type="button" className="btn btn-ghost btn-sm" onClick={this.copy}>
              复制错误信息
            </button>
          </p>
        </div>
      </div>
    )
  }
}
