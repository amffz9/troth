// What forms and the settings are made of: groups with their name in the rail
// at the left, fields with their label above, and choices with an explanation.
import type { ComponentChildren } from "preact";
import { useLayoutEffect, useRef } from "preact/hooks";
import { T } from "./ui";

/** words are others it can be found by in the search of the settings. */
export function Group(props: { title: string; words?: string; children: ComponentChildren }) {
  return (
    <fieldset class="group" data-words={props.words}>
      <legend>{props.title}</legend>
      <div class="group-body">{props.children}</div>
    </fieldset>
  );
}

/** What was refused about a field, at that field. It comes into view, but the focus stays where it is. */
function Refusal(props: { id: string; text: string; children?: ComponentChildren }) {
  const line = useRef<HTMLParagraphElement>(null);
  useLayoutEffect(() => line.current?.scrollIntoView({ block: "nearest" }), [props.text]);
  return (
    <p ref={line} id={props.id} class="refusal" role="alert">
      <T text={props.text} /> {props.children}
    </p>
  );
}

export function TextField(props: {
  id: string;
  label: string;
  value: string;
  onInput?: (value: string) => void;
  /** Called when the field is left or Enter is pressed, for a value that takes effect by itself. */
  onChange?: (value: string) => void;
  hint?: ComponentChildren;
  /** Why the value was refused; shown instead of the hint. */
  refusal?: string;
  /** What can be done about the refusal. */
  remedy?: ComponentChildren;
  isSecret?: boolean;
  numeric?: boolean;
  short?: boolean;
  maxLength?: number;
  /** The id of a datalist whose entries are suggested; any other text can still be typed. */
  list?: string;
}) {
  const { id, refusal, hint } = props;
  const isRefused = refusal !== undefined;
  return (
    <div class={"form-field" + (props.short ? " short" : "")}>
      <label for={id}>{props.label}</label>
      <input
        id={id}
        {...(props.isSecret ? ({ type: "password" } as const) : { type: "text" as const, list: props.list })}
        value={props.value}
        onInput={(event) => props.onInput?.(event.currentTarget.value)}
        onChange={(event) => props.onChange?.(event.currentTarget.value)}
        inputMode={props.numeric ? "numeric" : undefined}
        maxLength={props.maxLength}
        autocomplete="off"
        spellcheck={false}
        aria-invalid={isRefused}
        aria-describedby={isRefused || hint ? `hint-${id}` : undefined}
      />
      {isRefused ? (
        <Refusal id={`hint-${id}`} text={refusal}>
          {props.remedy}
        </Refusal>
      ) : (
        hint && (
          <p class="field-hint" id={`hint-${id}`}>
            {hint}
          </p>
        )
      )}
    </div>
  );
}

export interface Option<V extends string> {
  value: V;
  label: string;
  explanation?: string;
}

export function SelectField<V extends string>(props: {
  id: string;
  label: string;
  value: V;
  options: Array<Option<V>>;
  onChange: (value: V) => void;
}) {
  const { id, options } = props;
  return (
    <div class="form-field">
      <label for={id}>{props.label}</label>
      <select
        id={id}
        value={props.value}
        onChange={(event) => props.onChange(options[event.currentTarget.selectedIndex].value)}
      >
        {options.map(({ value, label }) => (
          <option key={value} value={value}>
            {label}
          </option>
        ))}
      </select>
    </div>
  );
}

/** One of a few short choices, beside each other. The arrow keys change it, as with any radio button. */
export function Segments<V extends string>(props: {
  name: string;
  label: string;
  value: V;
  options: Array<Option<V>>;
  onChange: (value: V) => void;
}) {
  return (
    <div class="form-field" role="radiogroup" aria-labelledby={`label-${props.name}`}>
      <span class="label" id={`label-${props.name}`}>
        {props.label}
      </span>
      <div class="segments">
        {props.options.map(({ value, label }) => (
          <label key={value}>
            <input
              type="radio"
              name={props.name}
              value={value}
              checked={value === props.value}
              onChange={() => props.onChange(value)}
            />
            <span>{label}</span>
          </label>
        ))}
      </div>
    </div>
  );
}

/** One of a few choices, each with what it means. */
export function Choices<V extends string>(props: {
  name: string;
  label: string;
  value: V;
  options: Array<Option<V>>;
  onChange: (value: V) => void;
}) {
  return (
    <div class="choices" role="radiogroup" aria-label={props.label}>
      {props.options.map(({ value, label, explanation }) => (
        <Choice
          key={value}
          type="radio"
          name={props.name}
          label={label}
          explanation={explanation}
          checked={value === props.value}
          onChange={() => props.onChange(value)}
        />
      ))}
    </div>
  );
}

export function Choice(props: {
  type: "radio" | "checkbox";
  id?: string;
  name?: string;
  label: string;
  explanation?: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label class="choice">
      <input
        type={props.type}
        id={props.id}
        name={props.name}
        checked={props.checked}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      <span>
        {props.label}
        {props.explanation && <span class="field-hint">{props.explanation}</span>}
      </span>
    </label>
  );
}
