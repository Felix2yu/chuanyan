import { Component, type ErrorInfo, type ReactNode } from 'react';

import { translate } from '../i18n/messages';

interface Props {
  children: ReactNode;
}

interface State {
  error: Error | null;
}

/** 任一页面渲染异常时兜底，避免整站白屏。 */
export class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null };

  static getDerivedStateFromError(error: Error): State {
    return { error };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error('界面渲染失败', error, info.componentStack);
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="page">
        <div className="panel">
          <h2>{translate('errorBoundary.title')}</h2>
          <p className="field-hint">{translate('errorBoundary.body')}</p>
          <p className="mono field-hint">{this.state.error.message}</p>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => window.location.reload()}
          >
            {translate('errorBoundary.reload')}
          </button>
        </div>
      </div>
    );
  }
}
