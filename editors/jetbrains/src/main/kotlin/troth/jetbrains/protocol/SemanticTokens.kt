package troth.jetbrains.protocol

/** A stretch of a document, in offsets of its text, and what it is: `keyword`, `string` and so on. */
data class ColouredRange(val start: Int, val end: Int, val type: String)

/**
 * Reads the answer to `textDocument/semanticTokens/full`: five numbers for
 * each token, which are the lines down from the token before, the characters
 * from it (from the line's start on a new line), the length, the index of
 * the type in the legend, and modifiers.
 *
 * Characters are UTF-16 code units and lines end at \n, as in the text the
 * plugin sends (see [Positions]). A token that does not fit the text, or has
 * a type the legend lacks, is left out: the text may have changed since.
 */
object SemanticTokens {
    fun decode(text: CharSequence, data: List<Int>, legend: List<String>): List<ColouredRange> {
        val lineStarts = lineStarts(text)
        val out = ArrayList<ColouredRange>(data.size / 5)
        var line = 0
        var character = 0
        for (i in 0..data.size - 5 step 5) {
            val deltaLine = data[i]
            line += deltaLine
            character = if (deltaLine == 0) character + data[i + 1] else data[i + 1]
            val type = legend.getOrNull(data[i + 3]) ?: continue
            if (line >= lineStarts.size) break
            val start = lineStarts[line] + character
            val end = start + data[i + 2]
            val lineEnd = if (line + 1 < lineStarts.size) lineStarts[line + 1] - 1 else text.length
            if (start < end && end <= lineEnd) out.add(ColouredRange(start, end, type))
        }
        return out
    }

    /** What an answer holds: the numbers of `data`, or none if it has another form. */
    fun dataOf(answer: Any?): List<Int> = answer.obj()?.get("data").list().mapNotNull { (it as? Number)?.toInt() }

    private fun lineStarts(text: CharSequence): IntArray {
        val starts = ArrayList<Int>()
        starts.add(0)
        for (i in text.indices) if (text[i] == '\n') starts.add(i + 1)
        return starts.toIntArray()
    }
}
