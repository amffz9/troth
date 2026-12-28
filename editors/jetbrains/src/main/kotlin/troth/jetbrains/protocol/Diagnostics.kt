package troth.jetbrains.protocol

/** A name the database does not have: where it stands, in offsets of the text, and why. */
data class TrothWarning(val start: Int, val end: Int, val message: String)

/**
 * Reads the answer to `textDocument/diagnostic`: `{"kind": "full", "items":
 * [{"range", "message"}]}` (internal/editor/lsp/names.go). Troth sends
 * warnings only. One that does not fit the text is left out: the text may
 * have changed since.
 */
object Diagnostics {
    fun decode(text: CharSequence, answer: Any?): List<TrothWarning> =
        answer.obj()?.get("items").list().mapNotNull { item ->
            val range = Range.fromJson(item.obj()?.get("range")) ?: return@mapNotNull null
            val message = item.obj().str("message") ?: return@mapNotNull null
            val start = Positions.offsetOf(text, range.start)
            val end = Positions.offsetOf(text, range.end)
            if (start < end && end <= text.length) TrothWarning(start, end, message) else null
        }
}
