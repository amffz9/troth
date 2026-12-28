package troth.jetbrains.protocol

import org.junit.Assert.assertEquals
import org.junit.Test

class SemanticTokensTest {
    private val legend = listOf("keyword", "string", "comment")

    private fun shown(text: String, data: List<Int>) =
        SemanticTokens.decode(text, data, legend).joinToString(" ") { text.substring(it.start, it.end) + ":" + it.type }

    @Test
    fun readsTokensLineByLine() {
        val text = "SELECT 'a'\n  -- b\nFROM t"
        // SELECT; 'a' seven further on; the comment a line down at 2; FROM a line down at 0.
        val data = listOf(0, 0, 6, 0, 0, 0, 7, 3, 1, 0, 1, 2, 4, 2, 0, 1, 0, 4, 0, 0)
        assertEquals("SELECT:keyword 'a':string -- b:comment FROM:keyword", shown(text, data))
    }

    @Test
    fun countsUtf16Units() {
        val text = "'\uD834\uDD1E' FROM" // a character outside the BMP is two units
        assertEquals("'\uD834\uDD1E':string FROM:keyword", shown(text, listOf(0, 0, 4, 1, 0, 0, 5, 4, 0, 0)))
    }

    /** The text may have changed since Troth answered: what no longer fits is left out, the rest stays. */
    @Test
    fun leavesOutWhatDoesNotFit() {
        val text = "SELECT\nx"
        val data = listOf(
            0, 0, 6, 0, 0, // SELECT
            0, 3, 9, 0, 0, // runs past the end of its line
            0, 0, 1, 7, 0, // a type the legend does not have
            5, 0, 1, 0, 0, // a line the text does not have
        )
        assertEquals("SELECT:keyword", shown(text, data))
        assertEquals("", shown(text, listOf(0, 0, 6))) // not a whole token
    }

    @Test
    fun readsTheAnswer() {
        assertEquals(listOf(0, 0, 6, 0, 0), SemanticTokens.dataOf(mapOf("data" to listOf(0L, 0L, 6L, 0L, 0L))))
        assertEquals(emptyList<Int>(), SemanticTokens.dataOf(null))
    }
}
