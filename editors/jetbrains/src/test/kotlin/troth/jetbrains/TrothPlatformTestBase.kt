package troth.jetbrains

import com.intellij.injected.editor.EditorWindow
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.util.Disposer
import com.intellij.testFramework.PlatformTestUtil
import com.intellij.testFramework.fixtures.BasePlatformTestCase
import com.intellij.testFramework.fixtures.impl.TempDirTestFixtureImpl
import java.io.File
import troth.jetbrains.stub.StubProcess

/**
 * Platform tests against the experiment stub, run as its own process through
 * the plugin's real connection code. Files live in a real temporary folder,
 * since Troth only binds files on disk.
 */
abstract class TrothPlatformTestBase : BasePlatformTestCase() {
    protected lateinit var log: File

    protected open val stubArgs: List<String> = emptyList()

    override fun createTempDirTestFixture() = TempDirTestFixtureImpl()

    protected val service: TrothProjectService get() = TrothProjectService.get(project)

    override fun setUp() {
        super.setUp()
        val saved = TrothSettings.copy(TrothSettings.get().state)
        Disposer.register(testRootDisposable) { TrothSettings.get().loadState(saved) }
        TrothSettings.get().loadState(TrothSettings.State())
        startStub(stubArgs)
    }

    override fun tearDown() {
        try {
            service.stopNow()
        } finally {
            super.tearDown()
        }
    }

    protected fun startStub(args: List<String>) {
        service.stopNow()
        log = StubProcess.newLog()
        service.commandOverride = StubProcess.command(log) + args
        service.ensureStarted()
        waitFor("the stub connection") { service.isReady }
    }

    protected fun settings(change: TrothSettings.State.() -> Unit) {
        TrothSettings.get().state.change()
    }

    protected fun waitFor(what: String, timeoutMillis: Long = 20_000, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMillis
        while (!condition()) {
            if (System.currentTimeMillis() > deadline) fail("timed out waiting for $what; stub log: ${StubProcess.lines(log)}")
            PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
            Thread.sleep(10)
        }
    }

    protected fun stubLines() = StubProcess.lines(log)

    protected fun completionRequests() = stubLines().filter { it.startsWith("textDocument/completion") }

    protected fun hostEditor(): Editor = (myFixture.editor as? EditorWindow)?.delegate ?: myFixture.editor

    protected fun hostText(): String = hostEditor().document.text

    /** Selects the lookup item whose lookup string is [lookupString] and inserts it. */
    protected fun pick(lookupString: String) {
        val lookup = myFixture.lookup ?: fail("no popup; stub log: ${stubLines()}") as Nothing
        val item = lookup.items.firstOrNull { it.lookupString == lookupString } ?: fail("no item $lookupString in ${lookup.items.map { it.lookupString }}") as Nothing
        lookup.currentItem = item
        myFixture.finishLookup(com.intellij.codeInsight.lookup.Lookup.NORMAL_SELECT_CHAR)
    }

    /** The log must never hold source text: only methods, positions and lengths. */
    protected fun assertNoTextInLog() {
        for (line in stubLines()) {
            assertFalse(line, line.contains("SELECT") || line.contains("Orders") || line.contains("<?php"))
        }
    }
}
