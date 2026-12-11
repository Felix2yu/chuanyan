import { Link } from "react-router-dom";

import { ArrowRightIcon, SignalMark } from "../components/Icons";

export function NotFoundPage() {
  return (
    <div className="page">
      <div className="panel not-found">
        <SignalMark className="signal-mark--lg" />
        <span className="mono eyebrow">404 · NO SIGNAL</span>
        <h1>这个频段没有信号</h1>
        <p>你访问的页面不存在，或者已经被移动到别处。</p>
        <Link to="/inbox" className="btn btn-primary">
          返回收件箱
          <ArrowRightIcon size={16} />
        </Link>
      </div>
    </div>
  );
}
