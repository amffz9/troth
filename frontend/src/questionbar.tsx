// Draws the open question (questions.ts).
import { Icon } from "./icons";
import { answerFirst, answerQuestion, answerSafely } from "./questions";
import type { State } from "./store";
import { Btn, T } from "./ui";

export function QuestionBar(props: { appState: State }) {
  const { question } = props.appState;
  if (!question?.stillOpen()) return null;
  return (
    <div
      class="question"
      role="alertdialog"
      aria-labelledby="question-title"
      aria-describedby="question-text"
      onKeyDown={(event) => {
        if (event.key !== "Escape") return;
        answerSafely();
        event.stopPropagation();
      }}
    >
      <Icon name="warn" />
      <div>
        <p id="question-title">
          <T text={question.title} />
        </p>
        <p id="question-text">
          <T text={question.text} />
        </p>
        <div class="actions">
          <Btn id="safe-answer" cls="primary" onClick={answerFirst}>
            {question.safe}
          </Btn>
          <Btn onClick={answerQuestion}>{question.answer.label}</Btn>
        </div>
      </div>
    </div>
  );
}
