package troth.jetbrains

import com.intellij.codeInsight.lookup.LookupManager
import com.intellij.injected.editor.EditorWindow
import com.intellij.lang.injection.MultiHostInjector
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.testFramework.ExtensionTestUtil
import troth.jetbrains.completion.CompleteHereAction
import troth.jetbrains.completion.TrothCompletionContributor
import troth.jetbrains.completion.TrothLookupObject
import troth.jetbrains.stub.STUB_COLUMN
import troth.jetbrains.stub.STUB_DOLLAR

/**
 * Completion through the plugin's own client (path b) in the four PHP string
 * forms and a SQL file, against the experiment stub: the popup holds Troth's
 * items next to the IDE's, and picking one applies Troth's escaped edit.
 * Each form runs with the IDE's SQL injection into PHP strings on (the
 * Database Tools plugin is loaded in the test IDE) and off (all injectors
 * masked), the "bundled SQL support on and off" of the design's gates.
 */
class TrothCompletionTest : TrothPlatformTestBase() {
    private fun injectionOff() {
        ExtensionTestUtil.maskExtensions(com.intellij.openapi.extensions.ExtensionPointName<MultiHostInjector>(MultiHostInjector.MULTIHOST_INJECTOR_EP_NAME.name), emptyList(), testRootDisposable, true, project)
    }

    private fun checkForm(name: String, source: String, line: Int, expectInjected: Boolean, pickString: String, expected: String) {
        myFixture.configureByText(name, source)
        val caret = hostEditor().caretModel.offset
        val before = hostText()
        val expectedPosition = "$line:${caret - before.lastIndexOf('\n', caret - 1) - 1}"
        myFixture.completeBasic()
        val items = myFixture.lookupElementStrings ?: emptyList()
        println("EXPERIMENT (b) own client: file=$name injected=${myFixture.editor is EditorWindow} items=$items requests=${completionRequests()}")
        assertTrue("Troth's column in $items", STUB_COLUMN in items)
        assertTrue("Troth's \$ column in $items", STUB_DOLLAR in items)
        assertEquals("injected SQL editor", expectInjected, myFixture.editor is EditorWindow)
        assertTrue(myFixture.lookupElements!!.filter { it.`object` is TrothLookupObject }.all { it.lookupString in setOf(STUB_COLUMN, STUB_DOLLAR) })
        assertEquals(listOf("textDocument/completion $expectedPosition"), completionRequests())
        pick(pickString)
        println("EXPERIMENT (b) edit after picking $pickString: " + hostText().replace("\n", "\\n"))
        assertEquals(expected, hostText())
        assertNoTextInLog()
    }

    private val single = "<?php\n\$sql = 'SELECT o.<caret> FROM Orders o';\n"
    private val double = "<?php\n\$sql = \"SELECT o.<caret> FROM Orders o\";\n"
    private val heredoc = "<?php\n\$sql = <<<SQL\nSELECT o.<caret> FROM Orders o\nSQL;\n"
    private val nowdoc = "<?php\n\$sql = <<<'SQL'\nSELECT o.<caret> FROM Orders o\nSQL;\n"

    fun testSingleQuoted() = checkForm("a.php", single, 1, true, STUB_DOLLAR, "<?php\n\$sql = 'SELECT o.Total\$ FROM Orders o';\n")

    fun testDoubleQuotedEscapesDollar() = checkForm("b.php", double, 1, true, STUB_DOLLAR, "<?php\n\$sql = \"SELECT o.Total\\\$ FROM Orders o\";\n")

    fun testHeredocEscapesDollar() = checkForm("c.php", heredoc, 2, true, STUB_DOLLAR, "<?php\n\$sql = <<<SQL\nSELECT o.Total\\\$ FROM Orders o\nSQL;\n")

    fun testNowdoc() = checkForm("d.php", nowdoc, 2, true, STUB_DOLLAR, "<?php\n\$sql = <<<'SQL'\nSELECT o.Total\$ FROM Orders o\nSQL;\n")

    fun testSingleQuotedWithoutInjection() {
        injectionOff()
        checkForm("a.php", single, 1, false, STUB_COLUMN, "<?php\n\$sql = 'SELECT o.TrothStubColumn FROM Orders o';\n")
    }

    fun testDoubleQuotedWithoutInjection() {
        injectionOff()
        checkForm("b.php", double, 1, false, STUB_DOLLAR, "<?php\n\$sql = \"SELECT o.Total\\\$ FROM Orders o\";\n")
    }

    fun testHeredocWithoutInjection() {
        injectionOff()
        checkForm("c.php", heredoc, 2, false, STUB_DOLLAR, "<?php\n\$sql = <<<SQL\nSELECT o.Total\\\$ FROM Orders o\nSQL;\n")
    }

    fun testNowdocWithoutInjection() {
        injectionOff()
        checkForm("d.php", nowdoc, 2, false, STUB_DOLLAR, "<?php\n\$sql = <<<'SQL'\nSELECT o.Total\$ FROM Orders o\nSQL;\n")
    }

    /** Where the IDE has no SQL support of its own, SQL files are Troth's without a setting. */
    fun testWhoSuggestsAutomatically() {
        val auto = TrothCompletionContributor::automatic
        assertTrue(auto(TrothFiles.SQL, null, false, true, false))
        assertFalse(auto(TrothFiles.SQL, null, false, true, true))
        assertTrue(auto(TrothFiles.SQL, null, true, true, true))
        assertTrue(auto(TrothFiles.PHP, true, false, true, true))
        assertFalse(auto(TrothFiles.PHP, false, false, true, false)) // PHP code, not a string
        assertFalse(auto(TrothFiles.PHP, true, false, false, false))
        assertFalse(auto(null, null, true, true, false))
    }

    fun testSqlFileWhenAutomaticIsOn() {
        settings { autoSql = true }
        checkForm("q.sql", "SELECT o.<caret> FROM Orders o", 0, false, STUB_COLUMN, "SELECT o.TrothStubColumn FROM Orders o")
    }

    /** SQL files are left to the IDE by default; Troth: Complete Here asks Troth only. */
    fun testSqlFileDefaultsToTheIdeAndCompleteHereAsksTroth() {
        myFixture.configureByText("q.sql", "SELECT o.<caret> FROM Orders o")
        myFixture.completeBasic()
        val items = myFixture.lookupElementStrings ?: emptyList()
        assertFalse(items.toString(), STUB_COLUMN in items)
        assertTrue(completionRequests().isEmpty())
        LookupManager.hideActiveLookup(project)

        CompleteHereAction.run(project, myFixture.editor)
        waitFor("Troth's popup") { LookupManager.getActiveLookup(myFixture.editor) != null }
        val lookup = LookupManager.getActiveLookup(myFixture.editor)!!
        val strings = lookup.items.map { it.lookupString }
        assertEquals(listOf(STUB_DOLLAR, STUB_COLUMN).sorted(), strings.sorted())
        assertTrue(lookup.items.all { it.`object` is TrothLookupObject })
        pick(STUB_COLUMN)
        assertEquals("SELECT o.TrothStubColumn FROM Orders o", hostText())
    }

    /** S8: typing narrows the popup without a new request; the edit still lands right. */
    fun testFilteringAfterTyping() {
        myFixture.configureByText("a.php", single)
        myFixture.completeBasic()
        assertTrue(STUB_COLUMN in myFixture.lookupElementStrings!!)
        myFixture.type("Tro")
        assertEquals(listOf(STUB_COLUMN), myFixture.lookupElementStrings!!.filter { it == STUB_COLUMN || it == STUB_DOLLAR })
        assertEquals(1, completionRequests().size)
        pick(STUB_COLUMN)
        assertEquals("<?php\n\$sql = 'SELECT o.TrothStubColumn FROM Orders o';\n", hostText())
    }

    /** Text typed before asking reaches the server as incremental changes. */
    fun testChangesAreSyncedBeforeTheRequest() {
        myFixture.configureByText("a.php", "<?php\n\$sql = 'SELECT o.<caret> FROM Orders o';\n")
        myFixture.type("Tr")
        WriteCommandAction.runWriteCommandAction(project) { hostEditor().document.insertString(0, "\n\n") }
        myFixture.completeBasic() // one item starts with Tr: inserted at once
        assertEquals("\n\n<?php\n\$sql = 'SELECT o.TrothStubColumn FROM Orders o';\n", hostText())
        assertTrue(stubLines().toString(), stubLines().count { it.startsWith("textDocument/didChange") } >= 3)
        assertTrue(completionRequests().toString(), completionRequests().single() == "textDocument/completion 3:19")
        assertNoTextInLog()
    }

    /** The PHP PSI decides: outside a string literal Troth is not asked. */
    fun testOutsideAStringTrothIsNotAsked() {
        myFixture.configureByText("e.php", "<?php\n\$order = new Order();\n\$order-><caret>\n")
        myFixture.completeBasic()
        assertTrue(completionRequests().toString(), completionRequests().isEmpty())
    }

    /** Without any PHP support (no string locator) Troth itself decides; it is asked. */
    fun testWithoutPhpSupportTrothDecides() {
        ExtensionTestUtil.maskExtensions(TrothStringLocator.EP_NAME, emptyList(), testRootDisposable)
        injectionOff()
        myFixture.configureByText("a.php", single)
        myFixture.completeBasic()
        assertTrue(STUB_COLUMN in (myFixture.lookupElementStrings ?: emptyList()))
    }

    /** A file that is CRLF on disk, with an emoji before the caret: positions count the document's UTF-16 units. */
    fun testCrlfOnDiskAndEmoji() {
        val disk = "<?php\r\n// 😀 first\r\n\$sql = 'SELECT 😀, o. FROM Orders o';\r\n"
        val file = myFixture.tempDirFixture.createFile("crlf.php", disk)
        assertTrue(String(file.contentsToByteArray(), Charsets.UTF_8).contains("\r\n"))
        myFixture.configureFromExistingVirtualFile(file)
        val text = myFixture.editor.document.text
        assertFalse(text.contains('\r'))
        val caret = text.indexOf("o. FROM") + 2
        myFixture.editor.caretModel.moveToOffset(caret)
        myFixture.completeBasic()
        val lineStart = text.lastIndexOf('\n', caret - 1) + 1
        assertEquals("\$sql = 'SELECT 😀, o.".length, caret - lineStart) // the emoji is two units
        assertEquals(listOf("textDocument/completion 2:${caret - lineStart}"), completionRequests())
        assertTrue(stubLines().toString(), stubLines().any { it.startsWith("textDocument/didOpen lang=php") && it.endsWith("crs=0") })
        pick(STUB_COLUMN)
        assertEquals(text.substring(0, caret) + STUB_COLUMN + text.substring(caret), hostText())
    }
}

/** S9 (late answers): an answer that comes after the text changed is never shown. */
class TrothLateAnswerTest : TrothPlatformTestBase() {
    override val stubArgs = listOf("delay=1500")

    fun testAnswerAfterAChangeIsDropped() {
        myFixture.configureByText("q.sql", "SELECT o.<caret> FROM Orders o")
        CompleteHereAction.run(project, myFixture.editor)
        WriteCommandAction.runWriteCommandAction(project) { myFixture.editor.document.insertString(myFixture.editor.document.textLength, " ") }
        waitFor("the late answer") { completionRequests().isNotEmpty() }
        val deadline = System.currentTimeMillis() + 3000
        while (System.currentTimeMillis() < deadline) {
            com.intellij.testFramework.PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            Thread.sleep(20)
        }
        assertNull("no popup for a changed text", LookupManager.getActiveLookup(myFixture.editor))
    }

    fun testAnswerWithoutAChangeIsShown() {
        myFixture.configureByText("q.sql", "SELECT o.<caret> FROM Orders o")
        CompleteHereAction.run(project, myFixture.editor)
        waitFor("Troth's popup") { LookupManager.getActiveLookup(myFixture.editor) != null }
    }
}
