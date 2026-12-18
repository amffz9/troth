package troth.jetbrains.protocol

/** One completion item as Troth sends it, reduced to what the popup and the edit need. */
data class TrothItem(
    val label: String,
    val filterText: String,
    val sortText: String,
    val kind: Int,
    val type: String,
    val origin: String,
    val freshness: String,
    val detail: String,
    val edit: TextEdit?,
) {
    /** The tail after the name: its type. */
    val tailText: String get() = if (type.isBlank()) "" else " $type"

    /** The grey text on the right: where the name comes from, and how current it is. */
    val typeText: String
        get() = when (freshness) {
            "", "current" -> origin
            else -> if (origin.isBlank()) "($freshness)" else "$origin ($freshness)"
        }

    companion object {
        fun fromJson(v: Any?): TrothItem? {
            val m = v.obj() ?: return null
            val label = m.str("label") ?: return null
            val data = m.child("data")
            val labelDetails = m.child("labelDetails")
            val edit = m.child("textEdit")?.let { e ->
                val r = Range.fromJson(e["range"] ?: e["replace"]) ?: return@let null
                TextEdit(r, e.str("newText") ?: return@let null)
            }
            return TrothItem(
                label = label,
                filterText = m.str("filterText") ?: label,
                sortText = m.str("sortText") ?: label,
                kind = m.int("kind") ?: 0,
                type = data.str("type") ?: labelDetails.str("detail")?.trim() ?: "",
                origin = data.str("origin") ?: labelDetails.str("description") ?: "",
                freshness = data.str("freshness") ?: "",
                detail = m.str("detail") ?: "",
                edit = edit,
            )
        }
    }
}

data class TextEdit(val range: Range, val newText: String)

data class CompletionAnswer(val isIncomplete: Boolean, val items: List<TrothItem>) {
    companion object {
        val EMPTY = CompletionAnswer(false, emptyList())

        /** Reads a CompletionList or a bare item array; anything else is empty. */
        fun fromJson(v: Any?): CompletionAnswer = when (v) {
            is List<*> -> CompletionAnswer(false, v.mapNotNull { TrothItem.fromJson(it) })
            is Map<*, *> -> {
                val m = v.obj()
                CompletionAnswer(m.bool("isIncomplete"), m?.get("items").list().mapNotNull { TrothItem.fromJson(it) })
            }
            else -> EMPTY
        }
    }
}

/**
 * Applying a Troth edit inside a completion insert. The IDE has already put
 * the lookup string at [insertedFrom, insertedTo) of a text that was
 * [original] when the request was made. The plugin undoes that and applies
 * the edit Troth worked out against [original] instead: it is escaped for
 * the string literal and confined to it, which the lookup string is not.
 */
object EditPlan {
    /**
     * The text that brings the document back to [original]: replace
     * [insertedFrom, insertedTo) of [now] with the returned string. Null when
     * the document differs from [original] elsewhere, so the edit no longer
     * applies.
     */
    fun restore(original: CharSequence, now: CharSequence, insertedFrom: Int, insertedTo: Int): String? {
        if (insertedFrom < 0 || insertedTo < insertedFrom || insertedTo > now.length) return null
        val keptAfter = now.length - insertedTo
        val originalAfter = original.length - keptAfter
        if (originalAfter < insertedFrom || insertedFrom > original.length) return null
        if (!regionEquals(now, 0, original, 0, insertedFrom)) return null
        if (!regionEquals(now, insertedTo, original, originalAfter, keptAfter)) return null
        return original.subSequence(insertedFrom, originalAfter).toString()
    }

    /** [original] with [edit] applied, offsets as given. */
    fun apply(original: CharSequence, from: Int, to: Int, newText: String): String =
        original.subSequence(0, from).toString() + newText + original.subSequence(to, original.length)

    private fun regionEquals(a: CharSequence, aFrom: Int, b: CharSequence, bFrom: Int, length: Int): Boolean {
        if (aFrom + length > a.length || bFrom + length > b.length) return false
        for (i in 0 until length) if (a[aFrom + i] != b[bFrom + i]) return false
        return true
    }
}
