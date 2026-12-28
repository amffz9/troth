package troth.jetbrains

import com.intellij.lang.annotation.HighlightSeverity
import troth.jetbrains.protocol.Diagnostics
import troth.jetbrains.protocol.TrothWarning
import troth.jetbrains.stub.STUB_WRONG

/**
 * Troth's warnings in the editor, through the plugin's client against the
 * stub, which calls every [STUB_WRONG] a name the database does not have.
 */
class TrothWarningsTest : TrothPlatformTestBase() {
    private fun troths(): List<String> = myFixture.doHighlighting(HighlightSeverity.WARNING)
        .filter { it.description?.startsWith("Troth: ") == true }
        .map { it.text + " | " + it.description }

    private val told = "$STUB_WRONG | Troth: $STUB_WRONG is not a column of dbo.Orders."

    fun testAWrongNameIsMarkedInASqlFile() {
        myFixture.configureByText("q.sql", "SELECT o.$STUB_WRONG FROM Orders o")
        waitFor("the document at the stub") { stubLines().any { it.startsWith("textDocument/didOpen") } }
        waitFor("the warning") { troths() == listOf(told) }
        assertNoTextInLog()
    }

    /** A PHP file holds more than one language: the warning is shown once, in the string. */
    fun testAWrongNameIsMarkedOnceInAPhpString() {
        myFixture.configureByText("a.php", "<?php\n\$sql = 'SELECT o.$STUB_WRONG FROM Orders o';\n")
        waitFor("the document at the stub") { stubLines().any { it.startsWith("textDocument/didOpen") } }
        waitFor("the warning") { troths() == listOf(told) }
    }

    fun testWarningsAreReadFromTheAnswer() {
        val text = "SELECT a\nFROM Gone"
        val answer = mapOf("kind" to "full", "items" to listOf(
            mapOf("range" to mapOf("start" to mapOf("line" to 1, "character" to 5), "end" to mapOf("line" to 1, "character" to 9)), "message" to "Gone is not there."),
            // One past the end of the text is left out: the text changed since.
            mapOf("range" to mapOf("start" to mapOf("line" to 4, "character" to 0), "end" to mapOf("line" to 4, "character" to 3)), "message" to "late"),
            mapOf("message" to "no range"),
        ))
        assertEquals(listOf(TrothWarning(14, 18, "Gone is not there.")), Diagnostics.decode(text, answer))
        assertEquals(emptyList<TrothWarning>(), Diagnostics.decode(text, null))
    }
}
