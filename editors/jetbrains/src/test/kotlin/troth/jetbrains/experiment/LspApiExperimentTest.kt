package troth.jetbrains.experiment

import com.intellij.execution.configurations.GeneralCommandLine
import com.intellij.injected.editor.EditorWindow
import com.intellij.lang.injection.InjectedLanguageManager
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.platform.lsp.api.LspServerManager
import com.intellij.platform.lsp.api.LspServerState
import com.intellij.platform.lsp.api.LspServerSupportProvider
import com.intellij.platform.lsp.api.ProjectWideLspServerDescriptor
import com.intellij.testFramework.ExtensionTestUtil
import com.intellij.testFramework.PlatformTestUtil
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.testFramework.fixtures.impl.TempDirTestFixtureImpl
import java.io.File
import troth.jetbrains.stub.STUB_COLUMN
import troth.jetbrains.stub.StubProcess

/**
 * Experiment (a) of design/editor-plugins.md "JetBrains": the platform's own
 * LSP client (com.intellij.platform.lsp) against the experiment stub, in PHP
 * strings of each form and in a SQL file. Each case prints what the popup
 * held, so the run's output is the evidence; the assertions record what the
 * API does in this build, whichever way it goes.
 */
class LspApiExperimentTest : BasePlatformTestCase() {
    private lateinit var log: File

    override fun createTempDirTestFixture() = TempDirTestFixtureImpl()

    override fun setUp() {
        super.setUp()
        log = StubProcess.newLog()
        ExtensionTestUtil.maskExtensions(LspServerSupportProvider.EP_NAME, listOf(StubProvider(log)), testRootDisposable)
    }

    override fun tearDown() {
        try {
            LspServerManager.getInstance(project).stopServers(StubProvider::class.java)
        } finally {
            super.tearDown()
        }
    }

    class StubDescriptor(project: Project, private val log: File) : ProjectWideLspServerDescriptor(project, "Troth stub") {
        override fun isSupportedFile(file: VirtualFile) = file.extension in setOf("php", "sql")
        override fun createCommandLine() = GeneralCommandLine(StubProcess.command(log))
    }

    class StubProvider(private val log: File) : LspServerSupportProvider {
        override fun fileOpened(project: Project, file: VirtualFile, serverStarter: LspServerSupportProvider.LspServerStarter) {
            if (file.extension in setOf("php", "sql")) serverStarter.ensureServerStarted(StubDescriptor(project, log))
        }
    }

    private fun popupIn(name: String, text: String): Observation {
        myFixture.configureByText(name, text)
        val manager = LspServerManager.getInstance(project)
        manager.ensureServerStarted(StubProvider::class.java, StubDescriptor(project, log))
        val deadline = System.currentTimeMillis() + 30_000
        while (System.currentTimeMillis() < deadline) {
            PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            val servers = manager.getServersForProvider(StubProvider::class.java)
            if (servers.any { it.state == LspServerState.Running } && StubProcess.lines(log).any { it.startsWith("textDocument/didOpen") }) break
            Thread.sleep(50)
        }
        val injected = InjectedLanguageManager.getInstance(project).findInjectedElementAt(myFixture.file, myFixture.caretOffset)
        myFixture.completeBasic()
        val items = myFixture.lookupElementStrings ?: emptyList()
        val requests = StubProcess.lines(log).filter { it.startsWith("textDocument/completion") }
        val states = manager.getServersForProvider(StubProvider::class.java).map { it.state.toString() }
        val o = Observation(name, injected?.language?.id, items, requests, myFixture.editor is EditorWindow, states, StubProcess.lines(log))
        println("EXPERIMENT (a) LSP API: $o")
        return o
    }

    data class Observation(val file: String, val injectedLanguage: String?, val items: List<String>, val completionRequests: List<String>, val injectedEditor: Boolean, val serverStates: List<String>, val stubLog: List<String>) {
        val trothShown get() = STUB_COLUMN in items
    }

    /** Picks the item whose lookup string starts with [prefix] and returns the host file's text. */
    private fun pick(prefix: String): String {
        val lookup = myFixture.lookup ?: return "(no popup)"
        val item = lookup.items.firstOrNull { it.lookupString.startsWith(prefix) } ?: return "(no item $prefix)"
        lookup.currentItem = item
        myFixture.finishLookup(com.intellij.codeInsight.lookup.Lookup.NORMAL_SELECT_CHAR)
        val host = (myFixture.editor as? EditorWindow)?.delegate ?: myFixture.editor
        val text = host.document.text
        println("EXPERIMENT (a) edit after picking $prefix: " + text.replace("\n", "\\n"))
        return text
    }

    fun testSqlFile() {
        val o = popupIn("q.sql", "SELECT o.<caret> FROM Orders o")
        println("EXPERIMENT (a) sql file: Troth item shown = ${o.trothShown}")
        pick(STUB_COLUMN)
    }

    fun testPhpSingleQuoted() {
        val o = popupIn("a.php", "<?php\n\$sql = 'SELECT o.<caret> FROM Orders o';\n")
        println("EXPERIMENT (a) php single-quoted: Troth item shown = ${o.trothShown}")
        pick("Total")
    }

    fun testPhpDoubleQuoted() {
        val o = popupIn("b.php", "<?php\n\$sql = \"SELECT o.<caret> FROM Orders o\";\n")
        println("EXPERIMENT (a) php double-quoted: Troth item shown = ${o.trothShown}")
        pick("Total")
    }

    fun testPhpHeredoc() {
        val o = popupIn("c.php", "<?php\n\$sql = <<<SQL\nSELECT o.<caret> FROM Orders o\nSQL;\n")
        println("EXPERIMENT (a) php heredoc: Troth item shown = ${o.trothShown}")
        pick("Total")
    }

    fun testPhpNowdoc() {
        val o = popupIn("d.php", "<?php\n\$sql = <<<'SQL'\nSELECT o.<caret> FROM Orders o\nSQL;\n")
        println("EXPERIMENT (a) php nowdoc: Troth item shown = ${o.trothShown}")
        pick("Total")
    }
}
