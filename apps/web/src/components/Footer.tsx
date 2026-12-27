import { useParams } from "@tanstack/react-router";
import { useMessages } from "../i18n";
import { repository } from "../lib/site";

export function Footer() {
  const { footer } = useMessages();
  const { locale } = useParams({ from: "/$locale" });
  return (
    <footer>
      <div className="wrap">
        <p>{footer.note}</p>
        <div className="footer-links">
          <a href={`/${locale}/privacy`}>{footer.privacy}</a>
          <a href={`${repository}/blob/main/LICENSE`} target="_blank" rel="noopener">
            {footer.license}
          </a>
          <a href={repository} target="_blank" rel="noopener">
            GitHub
          </a>
        </div>
      </div>
    </footer>
  );
}
