package troth.jetbrains.protocol

/**
 * How to write a `*` out as the names of its columns: the one action in the
 * answer to `textDocument/codeAction` (internal/editor/lsp/codeaction.go).
 * It fits only the [version] of the document it was made for. The new texts
 * are ready for the string literal they go into.
 */
data class StarEdit(val version: Int, val replacements: List<Replacement>) {
    data class Replacement(val range: Range, val newText: String)

    companion object {
        /** LSP's kind for a change that leaves the meaning as it is. */
        const val KIND = "refactor.rewrite"

        /** Null when Troth offers nothing, or an answer that cannot be read as a whole. */
        fun fromJson(answer: Any?): StarEdit? {
            val change = answer.list().firstOrNull().obj().child("edit")?.get("documentChanges").list().singleOrNull().obj()
            val version = change.child("textDocument").int("version") ?: return null
            val edits = change?.get("edits").list().ifEmpty { return null }
            return StarEdit(version, edits.map { replacement(it) ?: return null })
        }

        private fun replacement(edit: Any?): Replacement? =
            Replacement(Range.fromJson(edit.obj()?.get("range")) ?: return null, edit.obj().str("newText") ?: return null)
    }
}
