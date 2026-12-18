package troth.jetbrains.protocol

import kotlin.random.Random
import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * The plugin sends an editor document's text: line ends are \n whatever the
 * file has on disk, offsets are UTF-16 code units. These tests check that
 * the positions it sends are the ones the server computes from that text,
 * using a port of internal/editor/lsp/text.go (Offset, PositionAt) as the
 * reference.
 */
class PositionsTest {
    /** text.go PositionAt with Encoding UTF16, on a Java string (UTF-16 already). */
    private fun serverPositionAt(text: String, offsetUtf16: Int): Position {
        var line = 0
        var lineAt = 0
        var i = 0
        val off = if (offsetUtf16 in 1 until text.length && text[offsetUtf16 - 1] == '\r' && text[offsetUtf16] == '\n') offsetUtf16 - 1 else offsetUtf16
        while (i < off) {
            when (text[i]) {
                '\n' -> { line++; lineAt = i + 1 }
                '\r' -> if (!(i + 1 < text.length && text[i + 1] == '\n')) { line++; lineAt = i + 1 }
            }
            i++
        }
        return Position(line, off - lineAt)
    }

    /** text.go Offset with Encoding UTF16. */
    private fun serverOffset(text: String, p: Position): Int {
        var at = 0
        repeat(p.line) {
            var i = at
            while (i < text.length && text[i] != '\n' && text[i] != '\r') i++
            if (i >= text.length) return text.length
            if (text[i] == '\r' && i + 1 < text.length && text[i + 1] == '\n') i++
            at = i + 1
        }
        var units = 0
        while (at < text.length && text[at] != '\n' && text[at] != '\r') {
            val u = if (Character.isHighSurrogate(text[at]) && at + 1 < text.length && Character.isLowSurrogate(text[at + 1])) 2 else 1
            if (units + u > p.character) break
            units += u
            at += u
        }
        return at
    }

    /** What IntelliJ does to a file's text when it loads it into a document. */
    private fun normalize(disk: String) = disk.replace("\r\n", "\n").replace('\r', '\n')

    private val fixtures = listOf(
        "SELECT o. FROM Orders o",
        "<?php\r\n\$sql = 'SELECT o. FROM Billing.dbo.Orders o';\r\n",
        "<?php\r\n// 😀 emoji first\r\n\$a = \"SELECT 😀, o. FROM Orders o\";\r\n",
        "line\rold mac\r\nmixed\n\nend 𝄞 music",
        "",
        "\n\n",
    )

    @Test
    fun matchesTheServerOnTheTextSent() {
        for (disk in fixtures) {
            val doc = normalize(disk)
            for (off in 0..doc.length) {
                // Never between the halves of a surrogate pair: IntelliJ's caret is not there either.
                if (off in 1 until doc.length && Character.isLowSurrogate(doc[off]) && Character.isHighSurrogate(doc[off - 1])) continue
                val p = Positions.positionAt(doc, off)
                assertEquals("position of $off in ${doc.replace("\n", "\\n")}", serverPositionAt(doc, off), p)
                assertEquals("offset of $p", off, Positions.offsetOf(doc, p))
                assertEquals("server offset of $p", off, serverOffset(doc, p))
            }
        }
    }

    @Test
    fun crlfFileGivesTheSamePositionsAsItsDocument() {
        // A file that is CRLF on disk: the server would count the same lines
        // and characters in either text, so sending the document is safe.
        val disk = "<?php\r\n\$sql = 'SELECT o.';\r\n"
        val doc = normalize(disk)
        val docOffset = doc.indexOf("o.") + 2
        val diskOffset = disk.indexOf("o.") + 2
        assertEquals(Position(1, 17), Positions.positionAt(doc, docOffset))
        assertEquals(serverPositionAt(disk, diskOffset), Positions.positionAt(doc, docOffset))
    }

    @Test
    fun emojiCountsTwoUnits() {
        val doc = "a😀b"
        assertEquals(Position(0, 3), Positions.positionAt(doc, 3))
        // Half a surrogate pair means its start, as the server reads it.
        assertEquals(1, Positions.offsetOf(doc, Position(0, 2)))
        assertEquals(serverOffset(doc, Position(0, 2)), Positions.offsetOf(doc, Position(0, 2)))
        // Past the end of the line means its end; past the last line, the end of the text.
        assertEquals(4, Positions.offsetOf(doc, Position(0, 99)))
        assertEquals(4, Positions.offsetOf(doc, Position(5, 0)))
    }

    /** text.go ApplyChange: what the server does with a didChange. */
    private fun serverApply(text: String, r: Range, newText: String): String {
        val from = serverOffset(text, r.start)
        val to = serverOffset(text, r.end)
        return text.substring(0, from) + newText + text.substring(to)
    }

    @Test
    fun incrementalChangesKeepTheServerInStep() {
        val rnd = Random(7)
        val alphabet = listOf("a", "b", "\n", "😀", "é", " ", "'", "\$")
        var text = "<?php\n\$sql = 'SELECT 😀 o. FROM t';\n"
        repeat(2000) {
            val from = rnd.nextInt(text.length + 1).let { if (it in 1 until text.length && Character.isLowSurrogate(text[it])) it - 1 else it }
            var to = (from + rnd.nextInt(6)).coerceAtMost(text.length)
            if (to in 1 until text.length && Character.isLowSurrogate(text[to])) to++
            val insert = (0 until rnd.nextInt(4)).joinToString("") { alphabet[rnd.nextInt(alphabet.size)] }
            val old = text.substring(from, to)
            val after = text.substring(0, from) + insert + text.substring(to)
            val range = Positions.rangeBeforeChange(after, from, old)
            assertEquals(after, serverApply(text, range, insert))
            text = after
        }
    }
}
