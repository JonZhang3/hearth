import logo from "../../assets/logo.svg";
import { type DocsLocale, docsLocales } from "../../docs/contents";
import { texts } from "../../docs/texts";
import { useMessages } from "../../i18n";
import { repository } from "../../lib/site";
import { HeaderPickers } from "../Header";
import { Icon } from "../Icon";
import { DocsSearch } from "./DocsSearch";

export function DocsHeader({ locale }: { locale: DocsLocale }) {
  const { header } = useMessages();
  return (
    <header className="docs-header">
      <div className="docs-wrap bar">
        <div className="docs-brand">
          <a className="brand" href={`/${locale}`}>
            <img alt="" src={logo} />
            Hearth
          </a>
          <a href={`/${locale}/docs`}>{texts[locale].title}</a>
        </div>
        <DocsSearch locale={locale} />
        <nav>
          <a href={`/${locale}`}>{texts[locale].home}</a>
          <a href={repository} target="_blank" rel="noopener">
            GitHub <Icon name="external" />
          </a>
        </nav>
        <div className="controls">
          <HeaderPickers languages={docsLocales} />
          <a href={`/${locale}#download`} className="small dark">
            {header.download}
          </a>
        </div>
      </div>
    </header>
  );
}
