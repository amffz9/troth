package troth.jetbrains

import com.intellij.openapi.editor.DefaultLanguageHighlighterColors
import troth.jetbrains.highlight.TrothColours

/**
 * Troth's colours on a document, through the plugin's client against the
 * stub, which calls every SELECT and FROM a keyword.
 */
class TrothColoursTest : TrothPlatformTestBase() {
    private fun coloured(): List<String> {
        val document = hostEditor().document
        return TrothColours.shownOn(document).filter { it.isValid }.sortedBy { it.startOffset }
            .map { document.text.substring(it.startOffset, it.endOffset) + ":" + it.textAttributesKey?.externalName }
    }

    private val keyword = DefaultLanguageHighlighterColors.KEYWORD.externalName

    fun testSqlInAPhpStringIsColouredAndFollowsTyping() {
        settings { colour = TrothSettings.COLOUR_ALWAYS }
        myFixture.configureByText("a.php", "<?php\n\$sql = 'SELECT 1 <caret>';\n")
        waitFor("the colours") { coloured() == listOf("SELECT:$keyword") }

        myFixture.type("FROM t")
        waitFor("the colours after typing") { coloured() == listOf("SELECT:$keyword", "FROM:$keyword") }
        assertNoTextInLog()
    }

    fun testNeverLeavesTheDocumentAlone() {
        settings { colour = TrothSettings.COLOUR_NEVER }
        myFixture.configureByText("a.php", "<?php\n\$sql = 'SELECT 1';\n")
        waitFor("the document at the stub") { stubLines().any { it.startsWith("textDocument/didOpen") } }
        Thread.sleep(600)
        com.intellij.testFramework.PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
        assertEquals(emptyList<String>(), coloured())
        assertFalse(stubLines().toString(), stubLines().any { it.startsWith("textDocument/semanticTokens") })
    }

    /**
     * Left to itself Troth colours only what the IDE does not. These tests
     * run with the IDE's database support on, which colours SQL files and
     * SQL in PHP strings itself.
     */
    fun testAutomaticGivesWayToTheIdesOwnSqlSupport() {
        val php = myFixture.configureByText("a.php", "<?php\n").virtualFile
        val sql = myFixture.configureByText("a.sql", "SELECT 1").virtualFile
        assertEquals(TrothSettings.COLOUR_AUTO, TrothSettings.get().colour)
        assertFalse(TrothColours.wanted(project, php))
        assertFalse(TrothColours.wanted(project, sql))
        settings { colour = TrothSettings.COLOUR_ALWAYS }
        assertTrue(TrothColours.wanted(project, sql))
    }
}
