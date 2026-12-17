// Draws the messages (messages.ts).
import { useEffect, useRef } from "preact/hooks";
import { Icon } from "./icons";
import { ageMessages, closeMessage, type Message } from "./messages";
import { focusPageSoon } from "./opentabs";
import type { State } from "./store";
import { Btn, T } from "./ui";

export function MessageList(props: { appState: State }) {
  const { messages } = props.appState;
  const list = useRef<HTMLDivElement>(null);
  const some = messages.length > 0;
  useEffect(() => {
    if (!some) return;
    const timer = window.setInterval(() => {
      // Whoever points at a message, or is in it, is reading it.
      if (!list.current?.matches(":hover, :focus-within")) ageMessages();
    }, 1000);
    return () => window.clearInterval(timer);
  }, [some]);
  return (
    <div ref={list} class="messages" role="status" aria-label="Messages">
      {messages.map((message) => (
        <MessageView key={message.id} message={message} />
      ))}
    </div>
  );
}

function MessageView(props: { message: Message }) {
  const { message } = props;
  const close = () => {
    closeMessage(message.id);
    focusPageSoon(); // the button that had the focus is gone
  };
  return (
    <div class={`message t-${message.tone}`}>
      <p>
        <T text={message.text} />
      </p>
      {message.action && (
        <Btn
          onClick={() => {
            close();
            message.action!.run();
          }}
        >
          {message.action.label}
        </Btn>
      )}
      <button type="button" class="icon-button" aria-label="Close this message" title="Close" onClick={close}>
        <Icon name="close" />
      </button>
    </div>
  );
}
