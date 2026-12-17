// SQL text cut into lines and tokens, for light colouring only. The text itself
// is never changed: the tokens of a text, put together, are the text again.

export type SqlKind = "" | "keyword" | "string" | "comment" | "number";
export interface SqlPart {
  text: string;
  kind: SqlKind;
}

// In the order they are tried. A comment or string that does not end goes to the end of the text.
const tokens =
  /(?<comment>--[^\n]*|\/\*[^]*?(?:\*\/|$))|(?<string>N?'(?:[^']|'')*(?:'|$))|(?<name>\[(?:[^\]]|\]\])*\]|"[^"]*"|[\p{L}_@#][\p{L}\p{N}_@$#]*)|(?<number>\d+(?:\.\d+)?)/gu;

const keywords = new Set(
  `ADD AFTER ALL ALTER AND AS ASC BEGIN BETWEEN BREAK BY CASCADE CASE CATCH CHECK CLOSE CLUSTERED COMMIT
  CONSTRAINT CONTINUE CREATE CROSS CURSOR DATABASE DEALLOCATE DECLARE DEFAULT DELETE DESC DISTINCT DROP ELSE
  END EXEC EXECUTE EXISTS FETCH FOR FOREIGN FROM FULL FUNCTION GO GROUP HAVING IDENTITY IF IN INCLUDE INDEX
  INNER INSERT INSTEAD INTO IS JOIN KEY LEFT LIKE MERGE NEXT NO NONCLUSTERED NOT NULL OF OFF ON OPEN OR ORDER
  OUTER OUTPUT OVER PARTITION PERSISTED PRIMARY PRINT PROC PROCEDURE RAISERROR REFERENCES RETURN RETURNS RIGHT
  ROLLBACK SCHEMA SELECT SEQUENCE SET SYNONYM TABLE THEN THROW TOP TRAN TRANSACTION TRIGGER TRY UNION UNIQUE
  UPDATE USING VALUES VIEW WHEN WHERE WHILE WITH`.split(/\s+/),
);

/** A part of a text that has a colour, and where in the text it begins. */
export interface SqlToken extends SqlPart {
  from: number;
}

/** The parts that have a colour, in their order. */
export function sqlTokens(text: string): SqlToken[] {
  const coloured: SqlToken[] = [];
  for (const match of text.matchAll(tokens)) {
    const kind = kindOf(match);
    if (kind) coloured.push({ from: match.index, text: match[0], kind });
  }
  return coloured;
}

const changing = new Set(
  `ALTER BACKUP BULK CREATE DBCC DELETE DENY DROP EXEC EXECUTE GRANT INSERT INTO KILL MERGE RESTORE REVOKE
  SHUTDOWN TRUNCATE UPDATE UPDATETEXT WRITETEXT`.split(/\s+/),
);

/** Whether a text may change something: it names such a statement outside its comments and strings. */
export function changesSomething(text: string): boolean {
  for (const { groups } of text.matchAll(tokens))
    if (groups?.name && changing.has(groups.name.toUpperCase())) return true;
  return false;
}

/** A carriage return before a line feed is an ordinary line break in SQL Server's texts. */
export function sqlLines(text: string): SqlPart[][] {
  const lines: SqlPart[][] = [[]];
  const add = (part: string, kind: SqlKind) => {
    const [first, ...more] = part.split("\n");
    if (first) lines.at(-1)!.push({ text: first, kind });
    for (const line of more) lines.push(line ? [{ text: line, kind }] : []);
  };
  const source = text.replaceAll("\r\n", "\n").replace(/\n$/, "");
  let end = 0;
  for (const token of sqlTokens(source)) {
    add(source.slice(end, token.from), "");
    add(token.text, token.kind);
    end = token.from + token.text.length;
  }
  add(source.slice(end), "");
  return lines;
}

function kindOf(match: RegExpMatchArray): SqlKind {
  const { comment, string, number } = match.groups!;
  if (comment !== undefined) return "comment";
  if (string !== undefined) return "string";
  if (number !== undefined) return "number";
  return keywords.has(match[0].toUpperCase()) ? "keyword" : "";
}
