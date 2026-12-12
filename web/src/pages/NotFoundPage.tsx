import { Link } from "react-router-dom";

import { ArrowRightIcon, SignalMark } from "../components/Icons";
import { useI18n } from "../i18n/I18nProvider";

export function NotFoundPage() {
  const { t } = useI18n();
  return (
    <div className="page">
      <div className="panel not-found">
        <SignalMark className="signal-mark--lg" />
        <span className="mono eyebrow">{t("notFound.eyebrow")}</span>
        <h1>{t("notFound.title")}</h1>
        <p>{t("notFound.body")}</p>
        <Link to="/inbox" className="btn btn-primary">
          {t("notFound.back")}
          <ArrowRightIcon size={16} />
        </Link>
      </div>
    </div>
  );
}
