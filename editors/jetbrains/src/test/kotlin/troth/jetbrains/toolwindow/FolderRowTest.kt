package troth.jetbrains.toolwindow

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import troth.jetbrains.protocol.TrothStatus
import troth.jetbrains.protocol.WorkspaceFolder

/** What a row of the tool window says and does for each state, without an IDE. */
class FolderRowTest {
    private val folder = WorkspaceFolder("file:///work/reports", "reports")
    private val running = TrothStatus.local("running", "")

    private fun status(state: String) = TrothStatus.local(state, "")

    private fun bound(database: String, freshness: String = "current") =
        TrothStatus("bound", target = TrothStatus.Target("p", "d", "Local SQL", database, false, emptyList()), freshness = freshness)

    private fun rowWith(vararg openFiles: TrothStatus) = FolderRow.of(folder, running, null, openFiles.toList())

    @Test
    fun aRowPerStateOfAnOpenFile() {
        val expected = mapOf(
            bound("Billing") to ("Local SQL / Billing" to RowStep.CHOOSE_DATABASE),
            bound("Billing", "stale") to ("Local SQL / Billing (stale)" to RowStep.CHOOSE_DATABASE),
            bound("Billing", "not-read") to ("Local SQL / Billing (not read)" to RowStep.CHOOSE_DATABASE),
            status("no-target") to ("not connected" to RowStep.CHOOSE_DATABASE),
            status("unbound-alias") to ("alias needs a target" to RowStep.CHOOSE_DATABASE),
            status("unbound") to ("not connected" to RowStep.CONNECT_FOLDER),
            status("pending") to ("approve in Troth" to RowStep.CONNECT_FOLDER),
            status("unmapped") to ("connect workspace" to RowStep.EXPLAIN_TARGET),
            status("rules-invalid") to ("rule file problem" to RowStep.EXPLAIN_TARGET),
            status("suspended") to ("review rules" to RowStep.EXPLAIN_TARGET),
            status("unavailable") to ("unavailable" to RowStep.EXPLAIN_TARGET),
            status("rules-unknown") to ("reading rules" to RowStep.NOTHING),
            status(TrothStatus.STARTING) to ("starting" to RowStep.NOTHING),
        )
        for ((status, row) in expected) assertEquals(status.state, row, rowWith(status).let { it.state to it.step })
    }

    @Test
    fun aRowPerStateOfTheLinkWhateverTheFilesHad() {
        val expected = mapOf(
            TrothStatus.STARTING to ("starting" to RowStep.NOTHING),
            TrothStatus.STOPPED to ("stopped" to RowStep.RESTART_CONNECTION),
            TrothStatus.NOT_FOUND to ("not installed" to RowStep.OPEN_SETTINGS),
            TrothStatus.DISCONNECTED to ("disconnected" to RowStep.RECONNECT_PROJECT),
            "restart-needed" to ("restart needed" to RowStep.RESTART_CONNECTION),
        )
        for ((state, row) in expected) assertEquals(state, row, FolderRow.of(folder, status(state), bound("Billing"), listOf(bound("Billing"))).let { it.state to it.step })
    }

    @Test
    fun theFoldersOwnDatabaseIsShownWithNoFileOpen() {
        fun rowOf(own: TrothStatus, vararg openFiles: TrothStatus) = FolderRow.of(folder, running, own, openFiles.toList())
        val row = rowOf(bound("Billing", "stale"))
        assertEquals("Local SQL / Billing (stale)" to RowStep.CHOOSE_DATABASE, row.state to row.step)
        // Files that have the same, or no answer yet, add nothing.
        assertEquals(row, rowOf(bound("Billing", "stale"), bound("Billing", "stale"), status(TrothStatus.STARTING), status("no-root")))
        assertEquals("Local SQL / Billing, open files: Local SQL / Reports", rowOf(bound("Billing"), bound("Reports"), bound("Billing")).state)
        assertEquals("not connected" to RowStep.CONNECT_FOLDER, rowOf(status("unbound")).let { it.state to it.step })
        // What is put right in Troth's settings is opened there.
        for (state in listOf("suspended", "unbound-alias")) assertEquals(state, RowStep.OPEN_IN_TROTH, rowOf(status(state)).step)
    }

    @Test
    fun withAnOlderTrothAndNoFileOpenTheRowSaysHowToSeeTheDatabase() {
        val rows = listOf(FolderRow.of(folder, null, null, emptyList()), rowWith(), rowWith(status("unsupported"), status("no-root")))
        for (row in rows) assertEquals(FolderRow.NO_FILE_OPEN to RowStep.CHOOSE_DATABASE, row.state to row.step)
    }

    @Test
    fun filesWithDifferentDatabasesAreAllNamedOnce() {
        val row = rowWith(bound("Reports"), bound("Billing"), bound("Reports"), status(TrothStatus.STARTING))
        assertEquals("Local SQL / Billing, Local SQL / Reports", row.state)
        assertEquals(RowStep.CHOOSE_DATABASE, row.step)
        assertTrue(row.advice, row.advice.endsWith("This is what the files open in this folder have."))
        assertEquals(RowStep.CHOOSE_DATABASE, rowWith(bound("Billing"), status("unavailable")).step)
    }
}
