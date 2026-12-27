import { useMessages } from "../i18n";

export function Faq() {
  const { title, items } = useMessages().faq;
  return (
    <section id="faq" className="wrap split">
      <div className="faq-title">
        <h2>{title}</h2>
        <svg className="art pondering" viewBox="120 0 365 470" aria-hidden="true" fill="none">
          <use href="#cap" />
          <path
            className="question-mark"
            d="M396 122q1-15 15-14c21 2 15 20 5 25q-10 6-9 16m-1 12v1"
            stroke="#ff732e"
            strokeWidth="8"
            strokeLinecap="round"
          />
        </svg>
      </div>
      <div className="questions">
        {items.map(({ question, answer }) => (
          <details key={question}>
            <summary>{question}</summary>
            <p>{answer}</p>
          </details>
        ))}
      </div>
    </section>
  );
}
