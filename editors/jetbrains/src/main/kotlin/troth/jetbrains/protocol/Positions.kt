package troth.jetbrains.protocol

/** An LSP position: a line and a UTF-16 code unit within it. */
data class Position(val line: Int, val character: Int) {
    fun toJson(): Map<String, Any?> = linkedMapOf("line" to line, "character" to character)

    companion object {
        fun fromJson(v: Any?): Position? {
            val m = v.obj() ?: return null
            return Position(m.int("line") ?: return null, m.int("character") ?: return null)
        }
    }
}

data class Range(val start: Position, val end: Position) {
    fun toJson(): Map<String, Any?> = linkedMapOf("start" to start.toJson(), "end" to end.toJson())

    companion object {
        fun fromJson(v: Any?): Range? {
            val m = v.obj() ?: return null
            return Range(Position.fromJson(m["start"]) ?: return null, Position.fromJson(m["end"]) ?: return null)
        }
    }
}

/**
 * Converts between offsets and LSP positions in the text the plugin sends.
 *
 * The plugin always sends an editor document's text, in which IntelliJ keeps
 * line ends as \n whatever the file has on disk, and offsets count UTF-16
 * code units. The plugin offers only `utf-16` as position encoding, so a
 * character within a line is the offset difference from the line start: the
 * server counts the same text the same way, including after a file that is
 * CRLF on disk and text with characters outside the BMP.
 */
object Positions {
    /** The position of [offset] in [text]; offsets outside the text are clamped. */
    fun positionAt(text: CharSequence, offset: Int): Position {
        val at = offset.coerceIn(0, text.length)
        var line = 0
        var lineStart = 0
        for (i in 0 until at) {
            if (text[i] == '\n') {
                line++
                lineStart = i + 1
            }
        }
        return Position(line, at - lineStart)
    }

    /**
     * The offset of [p] in [text], as the server reads it: a character past
     * the end of the line means the end of the line, a line past the end means
     * the end of the text, and half of a surrogate pair means its start.
     */
    fun offsetOf(text: CharSequence, p: Position): Int {
        if (p.line < 0) return 0
        var lineStart = 0
        var line = 0
        while (line < p.line) {
            val nl = indexOf(text, '\n', lineStart)
            if (nl < 0) return text.length
            lineStart = nl + 1
            line++
        }
        var lineEnd = indexOf(text, '\n', lineStart)
        if (lineEnd < 0) lineEnd = text.length
        var off = (lineStart + p.character.coerceAtLeast(0)).coerceAtMost(lineEnd)
        if (off in (lineStart + 1) until lineEnd && Character.isLowSurrogate(text[off]) && Character.isHighSurrogate(text[off - 1])) off--
        return off
    }

    /**
     * The range in the text before a change of the text that replaced
     * [oldFragment] at [offset]. The text before [offset] is the same before
     * and after the change, so [textAfter] gives the start.
     */
    fun rangeBeforeChange(textAfter: CharSequence, offset: Int, oldFragment: CharSequence): Range =
        rangeBeforeChange(positionAt(textAfter, offset), oldFragment)

    /** The same, from the position where the change starts. */
    fun rangeBeforeChange(start: Position, oldFragment: CharSequence): Range {
        val lastNl = oldFragment.lastIndexOf('\n')
        val end = if (lastNl < 0) {
            Position(start.line, start.character + oldFragment.length)
        } else {
            Position(start.line + oldFragment.count { it == '\n' }, oldFragment.length - lastNl - 1)
        }
        return Range(start, end)
    }

    private fun indexOf(text: CharSequence, c: Char, from: Int): Int {
        for (i in from until text.length) if (text[i] == c) return i
        return -1
    }
}
