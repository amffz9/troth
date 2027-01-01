package troth.jetbrains

import com.intellij.codeInsight.intention.IntentionAction
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.command.undo.UndoManager
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.testFramework.PlatformTestUtil
import troth.jetbrains.intention.WriteStarIntention
import troth.jetbrains.protocol.StarEdit
import troth.jetbrains.stub.STUB_COLUMNS

/** Alt+Enter on a *, through the plugin's client against the stub, which writes the first * out where Orders is named. */
class WriteStarTest : TrothPlatformTestBase() {
    private val sql = "SELECT <caret>* FROM Orders o"

    private fun open(name: String, text: String) {
        myFixture.configureByText(name, text)
        // Not the fixture's file, which in a string can be the SQL that the IDE reads there.
        val file = FileDocumentManager.getInstance().getFile(hostEditor().document)
        waitFor("the database") { service.statusOf(file).state == "bound" }
    }

    /** The intention as Alt+Enter lists it, or null. */
    private fun offered(): IntentionAction? = myFixture.availableIntentions.singleOrNull { it.text == WriteStarIntention.NAME }

    private fun choose() = myFixture.launchAction(offered() ?: throw AssertionError("not offered"))

    private fun waitForTheAnswer() {
        waitFor("the request") { stubLines().contains("textDocument/codeAction") }
        // The answer is used on the UI thread after it came.
        repeat(20) {
            PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            Thread.sleep(20)
        }
    }

    fun testAStarIsWrittenOutInASqlFileAsOneUndoStep() {
        open("q.sql", sql)
        choose()
        waitFor("the names") { hostText() == "SELECT $STUB_COLUMNS FROM Orders o" }
        val editor = OpenFiles.of(project).selectedEditor
        UndoManager.getInstance(project).undo(editor)
        assertEquals("SELECT * FROM Orders o", hostText())
        assertNoTextInLog()
    }

    fun testAStarIsWrittenOutInAPhpString() {
        open("a.php", "<?php\n\$sql = 'SELECT *<caret> FROM Orders o';\n")
        choose()
        waitFor("the names") { hostText() == "<?php\n\$sql = 'SELECT $STUB_COLUMNS FROM Orders o';\n" }
    }

    fun testItIsOfferedOnlyOnAStarOfSqlAndTrothIsNotAskedForThat() {
        open("a.php", "<?php\n\$area = 2 <caret>* 3;\n\$sql = 'SELECT * FROM Orders o';\n")
        assertNull("outside a string", offered())
        open("q.sql", "SELECT<caret> * FROM Orders o")
        assertNull("beside the *", offered())
        open("c.sql", "/*<caret> all */ SELECT * FROM Orders o")
        assertNull("a comment's mark", offered())
        open("d.sql", sql)
        assertNotNull(offered())
        assertFalse(stubLines().contains("textDocument/codeAction"))
    }

    fun testWhereTrothHasNothingNothingIsWritten() {
        open("q.sql", "SELECT 2 <caret>* 3")
        choose()
        waitForTheAnswer()
        assertEquals("SELECT 2 * 3", hostText())
    }

    fun testAnOlderTrothThatRefusesTheRequestChangesNothing() {
        startStub(listOf("old"))
        open("q.sql", sql)
        choose()
        waitForTheAnswer()
        assertEquals("SELECT * FROM Orders o", hostText())
    }

    fun testATextChangedMeanwhileIsLeftAlone() {
        startStub(listOf("delay=500"))
        open("q.sql", sql)
        choose()
        WriteCommandAction.runWriteCommandAction(project) { hostEditor().document.insertString(0, "-- new\n") }
        waitForTheAnswer()
        repeat(40) {
            PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            Thread.sleep(20)
        }
        assertEquals("-- new\nSELECT * FROM Orders o", hostText())
    }

    fun testAnAnswerIsReadAsAWholeOrNotAtAll() {
        fun answer(version: Int?, edit: Map<String, Any?>) = listOf(mapOf("edit" to mapOf("documentChanges" to listOf(
            mapOf("textDocument" to mapOf("uri" to "u", "version" to version), "edits" to listOf(edit)),
        ))))
        val place = mapOf("line" to 0, "character" to 7)
        val edit = mapOf("range" to mapOf("start" to place, "end" to place), "newText" to "Id")
        assertEquals("Id", StarEdit.fromJson(answer(3, edit))!!.replacements.single().newText)
        for (unusable in listOf(null, emptyList<Any>(), answer(null, edit), answer(3, mapOf("newText" to "Id")))) assertNull(StarEdit.fromJson(unusable))
    }
}
