package troth.jetbrains.stub

import java.util.concurrent.TimeUnit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import troth.jetbrains.protocol.JsonRpc
import troth.jetbrains.protocol.child
import troth.jetbrains.protocol.list
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/** The stub runs as a process and records positions, never text. */
class StubServerTest {
    @Test
    fun answersAndRecordsWithoutText() {
        val log = StubProcess.newLog()
        val process = ProcessBuilder(StubProcess.command(log)).redirectError(ProcessBuilder.Redirect.INHERIT).start()
        val rpc = JsonRpc(process.inputStream, process.outputStream, onNotification = { _, _ -> }).start()
        try {
            val init = rpc.request("initialize", mapOf("capabilities" to emptyMap<String, Any?>())).future.get(20, TimeUnit.SECONDS).obj()
            assertEquals("utf-16", init.child("capabilities").str("positionEncoding"))
            val secret = "SELECT o. FROM Orders o -- secret words"
            rpc.notify("textDocument/didOpen", mapOf("textDocument" to mapOf("uri" to "file:///x.sql", "languageId" to "sql", "version" to 1, "text" to secret)))
            val list = rpc.request("textDocument/completion", mapOf("textDocument" to mapOf("uri" to "file:///x.sql"), "position" to mapOf("line" to 0, "character" to 9))).future.get(20, TimeUnit.SECONDS).obj()
            val labels = list?.get("items").list().map { it.obj().str("label") }
            assertTrue(labels.toString(), STUB_COLUMN in labels)
            rpc.request("shutdown", null).future.get(20, TimeUnit.SECONDS)
            rpc.notify("exit", null)
            assertTrue(process.waitFor(20, TimeUnit.SECONDS))
            val lines = StubProcess.lines(log)
            assertTrue(lines.toString(), lines.contains("textDocument/completion 0:9"))
            assertFalse(lines.any { "secret" in it || "SELECT" in it })
        } finally {
            rpc.close()
            process.destroyForcibly()
        }
    }
}
