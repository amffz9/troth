package troth.jetbrains

import java.io.File
import java.nio.file.Files
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutionException
import java.util.concurrent.TimeUnit
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Assume.assumeTrue
import org.junit.Test
import troth.jetbrains.protocol.CompletionAnswer
import troth.jetbrains.protocol.FileUris
import troth.jetbrains.protocol.JsonRpc
import troth.jetbrains.protocol.Position
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.StarEdit
import troth.jetbrains.protocol.TrothOptions
import troth.jetbrains.protocol.TrothSession
import troth.jetbrains.protocol.TrothStatus
import troth.jetbrains.protocol.WorkspaceFolder
import troth.jetbrains.protocol.child
import troth.jetbrains.protocol.list
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/**
 * End to end against the real program, built from this repository:
 * `troth editor --demo` (the proxy) and, for the running half, `troth --demo`
 * built with the devserver tag so it runs without a window. Both get
 * temporary settings folders, so the user's Troth settings are untouched.
 *
 * A folder can only be approved in Troth's window, so this goes as far as the
 * protocol allows from an editor: not running, hand-over when Troth starts,
 * rules, unbound, a pending request, empty completion, refusals, and Troth
 * going away again.
 */
class RealServerTest {
    private val tmp: File = Files.createTempDirectory("troth-e2e").toFile()
    private val processes = mutableListOf<Process>()
    private var session: TrothSession? = null

    @After
    fun cleanUp() {
        try {
            session?.shutdown(1000)
        } catch (_: Exception) {
        }
        processes.forEach { it.destroy(); it.waitFor(5, TimeUnit.SECONDS); it.destroyForcibly() }
        tmp.deleteRecursively()
    }

    private val windows = (System.getProperty("os.name") ?: "").startsWith("Windows")

    private fun goBuild(root: File, out: File, vararg tags: String): Boolean {
        val cmd = mutableListOf("go", "build")
        if (tags.isNotEmpty()) cmd += listOf("-tags", tags.joinToString(","))
        cmd += listOf("-o", out.path, "./cmd/troth")
        val p = try {
            ProcessBuilder(cmd).directory(root).redirectErrorStream(true).start()
        } catch (_: Exception) {
            return false
        }
        val text = p.inputStream.bufferedReader().readText()
        if (!p.waitFor(300, TimeUnit.SECONDS) || p.exitValue() != 0) {
            println("go build failed: $text")
            return false
        }
        return out.isFile
    }

    /** `git archive HEAD | tar -x`: reads the repository, changes nothing in it. */
    private fun exportHead(root: File, into: File): Boolean = try {
        val tar = File(tmp, "head.tar")
        val git = ProcessBuilder("git", "archive", "--format=tar", "-o", tar.path, "HEAD").directory(root).redirectErrorStream(true).start()
        git.inputStream.readAllBytes()
        val ok = git.waitFor(120, TimeUnit.SECONDS) && git.exitValue() == 0
        val untar = ok && ProcessBuilder("tar", "-xf", tar.path, "-C", into.path).redirectErrorStream(true).start().let { it.inputStream.readAllBytes(); it.waitFor(120, TimeUnit.SECONDS) && it.exitValue() == 0 }
        untar && File(into, "cmd/troth/editor.go").isFile
    } catch (_: Exception) {
        false
    }

    private fun window(url: String, method: String, args: Any?): Any? {
        val reply = windowReply(url, method, args)
        assertNull("$method: ${reply.str("error")}", reply.str("error"))
        return reply["value"]
    }

    /** One call of the window's protocol on the devserver build (loopback only, test only). */
    private fun windowReply(url: String, method: String, args: Any?): Map<String, Any?> {
        val body = troth.jetbrains.protocol.Json.write(
            mapOf("object" to 0, "method" to 0, "args" to mapOf("methodName" to "troth/internal/shell.Service.Invoke", "args" to listOf(method, args))),
        )
        val client = java.net.http.HttpClient.newHttpClient()
        val request = java.net.http.HttpRequest.newBuilder(java.net.URI.create(url + "wails/runtime"))
            .header("Content-Type", "application/json")
            .POST(java.net.http.HttpRequest.BodyPublishers.ofString(body)).build()
        val response = client.send(request, java.net.http.HttpResponse.BodyHandlers.ofString())
        assertEquals(response.body(), 200, response.statusCode())
        return troth.jetbrains.protocol.Json.parse(response.body()).obj()!!
    }

    private fun applyEdit(text: String, item: troth.jetbrains.protocol.TrothItem): String {
        val e = item.edit!!
        val from = troth.jetbrains.protocol.Positions.offsetOf(text, e.range.start)
        val to = troth.jetbrains.protocol.Positions.offsetOf(text, e.range.end)
        return troth.jetbrains.protocol.EditPlan.apply(text, from, to, e.newText)
    }

    /** Settings folders of the test's own, for both programs. */
    private fun env(pb: ProcessBuilder): ProcessBuilder {
        val e = pb.environment()
        e["AppData"] = File(tmp, "roaming").also { it.mkdirs() }.path
        e["LocalAppData"] = File(tmp, "local").also { it.mkdirs() }.path
        e["APPDATA"] = e["AppData"]
        e["LOCALAPPDATA"] = e["LocalAppData"]
        e["XDG_CONFIG_HOME"] = File(tmp, "config").also { it.mkdirs() }.path
        e["XDG_STATE_HOME"] = File(tmp, "state").also { it.mkdirs() }.path
        return pb
    }

    private fun <T> get(r: JsonRpc.Request, read: (Any?) -> T): T = read(r.future.get(20, TimeUnit.SECONDS))

    /** What Troth colours in a document, as "text:type". */
    private fun colours(s: TrothSession, uri: String, text: String): String {
        val data = get(s.semanticTokens(uri)) { troth.jetbrains.protocol.SemanticTokens.dataOf(it) }
        return troth.jetbrains.protocol.SemanticTokens.decode(text, data, s.tokenTypes).joinToString(" ") { text.substring(it.start, it.end) + ":" + it.type }
    }

    private fun errorOf(r: JsonRpc.Request): Int = try {
        r.future.get(20, TimeUnit.SECONDS)
        fail("expected an error")
        0
    } catch (e: ExecutionException) {
        (e.cause as ResponseError).code
    }

    private fun waitFor(what: String, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + 20_000
        while (!condition()) {
            if (System.currentTimeMillis() > deadline) fail("timed out waiting for $what")
            Thread.sleep(25)
        }
    }

    @Test
    fun protocolAgainstTheRealProgram() {
        assumeTrue("set TROTH_E2E=0 to skip", System.getProperty("troth.e2e") != "0")
        val root = File(System.getProperty("troth.repo.root") ?: "../..")
        assumeTrue("the repository root with cmd/troth", File(root, "cmd/troth/editor.go").isFile)
        val exe = File(tmp, if (windows) "troth.exe" else "troth")
        val devExe = File(tmp, if (windows) "troth-dev.exe" else "troth-dev")
        var source = "working tree"
        // Someone may be mid-edit in the working tree; one more try after a pause.
        if (!goBuild(root, exe) && !(Thread.sleep(20_000).let { true } && goBuild(root, exe))) {
            // The working tree may be mid-change elsewhere; the last commit,
            // exported without touching the repository, is the next best.
            val head = File(tmp, "head").also { it.mkdirs() }
            assumeTrue("go and git are needed to build Troth", exportHead(root, head) && goBuild(head, exe))
            source = "git archive HEAD (the working tree did not build)"
            assertTrue("the devserver build", goBuild(head, devExe, "devserver"))
        } else {
            assertTrue("the devserver build", goBuild(root, devExe, "devserver"))
        }
        println("E2E built from the $source")

        // --- The proxy alone: Troth is not running. ---------------------------
        val proxy = env(ProcessBuilder(exe.path, "editor", "--demo")).redirectError(ProcessBuilder.Redirect.DISCARD).start()
        processes += proxy
        val changes = CopyOnWriteArrayList<String>()
        val serverRequests = CopyOnWriteArrayList<String>()
        val s = TrothSession(proxy.inputStream, proxy.outputStream, object : TrothSession.Listener {
            override fun statusChanged(reason: String?, state: String?, message: String?) {
                changes += "$reason/$state"
            }

            override fun serverRequest(method: String) {
                serverRequests += method
            }
        }).start()
        session = s
        val project = File(tmp, "shop").also { File(it, "src").mkdirs() }
        val folder = WorkspaceFolder(FileUris.fromPath(project.absolutePath.replace('\\', '/')), "shop")
        val init = s.initialize(ProcessHandle.current().pid(), "JetBrains test", "0", listOf(folder), TrothOptions())
        assumeTrue("a `troth --demo` of the user's is running; it would answer instead", init.child("troth").str("state") == "not-running")
        assertNotNull("the proxy offers completion from the start", init.child("capabilities")?.get("completionProvider"))
        assertEquals("utf-16", init.child("capabilities").str("positionEncoding"))

        val sqlUri = FileUris.fromPath(File(project, "src/report.sql").absolutePath.replace('\\', '/'))
        val text = "SELECT o.\nFROM Orders o"
        s.didOpen(sqlUri, "sql", 1, text)
        assertTrue(get(s.completion(sqlUri, Position(0, 9), true)) { CompletionAnswer.fromJson(it) }.items.isEmpty())
        // Keywords and the engine's functions need no Troth, and are never names.
        val wordsUri = FileUris.fromPath(File(project, "src/words.sql").absolutePath.replace('\\', '/'))
        s.didOpen(wordsUri, "sql", 1, "SELECT dated")
        assertEquals(listOf("DATEDIFF"), get(s.completion(wordsUri, Position(0, 12), true)) { CompletionAnswer.fromJson(it) }.items.map { it.label })
        // SQL is coloured while Troth is not running: the proxy reads the text itself.
        assertEquals("SELECT:keyword FROM:keyword", colours(s, sqlUri, text))
        val notRunning = get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }
        assertEquals("not-running", notRunning.state)
        assertEquals("start-troth", notRunning.action)
        assertEquals("not-running", get(s.explainTarget(sqlUri)) { it.obj() }?.str("state"))
        assertEquals("not-running", get(s.statusOfFolder(folder.uri)) { TrothStatus.fromJson(it)!! }.state)
        assertEquals(emptyList<Any?>(), get(s.writeStarOut(sqlUri, Position(0, 7))) { it })
        println("E2E not running: status=${notRunning.state} action=${notRunning.action}")

        // --- Troth starts: the proxy hands over; it offered everything already. -----
        val desktop = env(ProcessBuilder(devExe.path, "--demo", "--serve", "127.0.0.1:0")).redirectErrorStream(true).start()
        processes += desktop
        val desktopOut = CopyOnWriteArrayList<String>()
        Thread({ desktop.inputStream.bufferedReader().forEachLine { desktopOut += it } }, "troth-dev-out").apply { isDaemon = true }.start()
        waitFor("the proxy's hand-over (statusChanged running)") { "link/running" in changes }
        // The text typed meanwhile reaches Troth as a change of the handed-over document.
        s.didChange(sqlUri, 2, troth.jetbrains.protocol.Range(Position(0, 9), Position(0, 9)), "I")
        println("E2E hand-over: notifications=$changes requests=$serverRequests")

        // Rules not sent yet. The README says "rules-unknown"; the server reports
        // that only for an approved folder (resolve.go), so an unapproved one is "unbound".
        val first = get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }
        assertEquals("unbound", first.state)
        s.rules(folder.uri, null) // no .troth/scope.toml
        val unbound = get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }
        assertEquals("unbound", unbound.state)
        assertEquals("bind-folder", unbound.action)
        assertEquals("sql", unbound.language)
        println("E2E running: ${first.state} -> ${unbound.state} (${unbound.reason}) root=${unbound.rootLabel}")

        // Completion in an unbound folder: no names, and the same words from Troth itself.
        assertEquals(listOf("DATEDIFF"), get(s.completion(wordsUri, Position(0, 12), true)) { CompletionAnswer.fromJson(it) }.items.map { it.label })
        assertTrue(get(s.completion(sqlUri, Position(0, 10), true)) { CompletionAnswer.fromJson(it) }.items.isEmpty())
        assertNull(get(s.hover(sqlUri, Position(0, 7))) { it })
        assertNull(get(s.definition(sqlUri, Position(0, 7))) { it })

        // Bind Folder: a pending request only the user can answer, in Troth.
        val bind = get(s.requestBindingForRoot(folder.uri)) { it.obj() }
        assertEquals("pending", bind.str("state"))
        assertFalse(bind.str("request").isNullOrEmpty())
        val pending = get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }
        assertEquals("pending", pending.state)
        assertEquals("wait", pending.action)
        assertEquals("pending", get(s.statusOfFolder(folder.uri)) { TrothStatus.fromJson(it)!! }.state)
        assertEquals(bind.str("request"), pending.request)
        val explained = get(s.explainTarget(sqlUri)) { it.obj() }
        assertEquals("pending", explained.str("state"))
        println("E2E bind: request=${bind.str("request")} status=${pending.state}/${pending.action}")

        // Nothing is given for an unapproved folder.
        assertEquals(ResponseError.REFUSED, errorOf(s.previewStatement(sqlUri, null, Position(0, 3), false)))
        assertEquals(ResponseError.REFUSED, errorOf(s.objectText("troth://object/p/d/dbo/Orders")))
        assertEquals(ResponseError.REFUSED, errorOf(s.openObjectInTroth("troth://object/p/d/dbo/Orders")))
        assertEquals("{}", troth.jetbrains.protocol.Json.write(s.configure(TrothOptions(listOf(TrothOptions.Builder("where", 0, "condition")))).get(20, TimeUnit.SECONDS)))

        // A PHP file of the same folder.
        val phpUri = FileUris.fromPath(File(project, "src/Repo.php").absolutePath.replace('\\', '/'))
        val phpText = "<?php\n\$sql = 'SELECT o. FROM Orders o';\n"
        s.didOpen(phpUri, "php", 1, phpText)
        assertTrue(get(s.completion(phpUri, Position(1, 17), false)) { CompletionAnswer.fromJson(it) }.items.isEmpty())
        assertEquals("php", get(s.status(phpUri)) { TrothStatus.fromJson(it)!! }.language)
        // Colours need no approval: this folder still waits for one.
        assertEquals("SELECT:keyword FROM:keyword", colours(s, phpUri, phpText))

        // --- The user approves the request in Troth. -----------------------------
        // The devserver build serves the window's own call protocol on loopback;
        // this does what Settings > Editors > Approve does, with the demo's
        // shop-dev / Billing (the target of its seeded billing-site folder).
        val url = run {
            waitFor("the dev server's address") { desktopOut.any { it.startsWith("TROTH-DEV-URL ") } }
            desktopOut.first { it.startsWith("TROTH-DEV-URL ") }.removePrefix("TROTH-DEV-URL ").trim()
        }
        val editorsReply = windowReply(url, "editors", emptyMap<String, Any>())
        if (editorsReply.str("error")?.startsWith("unknown method") == true) {
            // HEAD before the window could approve editors (cmd/troth/main.go dropped api.Editors).
            println("E2E approval: not possible in this build (${editorsReply.str("error")}); bound state not checked")
        } else {
            approvedHalf(s, url, editorsReply["value"].obj()!!, bind.str("request")!!, sqlUri, phpUri, phpText)
            val whole = get(s.statusOfFolder(folder.uri)) { TrothStatus.fromJson(it)!! }
            assertEquals("Troth · Billing", troth.jetbrains.protocol.StatusText.widget(whole))
            assertEquals("bound", get(s.explainFolder(folder.uri)) { it.obj() }.str("state"))
            starHalf(s, project)
        }
        disconnectHalf(s, folder, sqlUri)
        goneHalf(s, desktop, changes, sqlUri, proxy)
    }

    private fun approvedHalf(s: TrothSession, url: String, editors: Map<String, Any?>, request: String, sqlUri: String, phpUri: String, phpText: String) {
        val target = editors["grants"].list().map { it.obj() }.first { it.str("root")!!.contains("billing-site") }!!["target"]
        val ours = editors["requests"].list().map { it.obj() }.first { it.str("id") == request }
        assertEquals("JetBrains test", ours.str("client"))
        window(url, "approveEditorRequest", mapOf("request" to request, "target" to target))
        waitFor("the bound status") { get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }.state == "bound" }
        val bound = get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }
        assertEquals("Troth · Billing", troth.jetbrains.protocol.StatusText.widget(bound))
        println("E2E approved in Troth: status=${bound.state} widget=\"${troth.jetbrains.protocol.StatusText.widget(bound)}\" target=${bound.target?.connection}/${bound.target?.databaseName}")

        // Completion in the .sql file: "SELECT o.I|" after the hand-over edit.
        val sqlAnswer = get(s.completion(sqlUri, Position(0, 10), true)) { CompletionAnswer.fromJson(it) }
        val id = sqlAnswer.items.first { it.label == "Id" }
        println("E2E sql completion: ${sqlAnswer.items.map { it.label + it.tailText + " [" + it.typeText + "]" }}")
        val sqlNow = "SELECT o.I\nFROM Orders o"
        assertEquals("SELECT o.Id\nFROM Orders o", applyEdit(sqlNow, id))

        // Completion in the PHP string, and the edit it gives.
        val phpAnswer = get(s.completion(phpUri, Position(1, 17), false)) { CompletionAnswer.fromJson(it) }
        println("E2E php completion: ${phpAnswer.items.map { it.label }}")
        val total = phpAnswer.items.first { it.label == "Total" }
        assertEquals("<?php\n\$sql = 'SELECT o.Total FROM Orders o';\n", applyEdit(phpText, total))

        // Hover, definition and the object's text.
        val hover = get(s.hover(sqlUri, Position(1, 7))) { troth.jetbrains.protocol.Markdown.hoverText(it)?.first }
        assertTrue(hover, hover!!.contains("Orders"))
        val definition = get(s.definition(sqlUri, Position(1, 7))) { it }
        val objectUri = definition.list().first().obj().str("uri")!!
        assertTrue(objectUri, objectUri.startsWith("troth://object/"))
        val objectText = get(s.objectText(objectUri)) { it.obj()!! }
        assertTrue(objectText.toString(), objectText.str("text")!!.contains("Orders"))
        println("E2E hover: ${hover.lines().first()} definition: $objectUri text: ${objectText.str("text")!!.lines().first()}")
        val explainedBound = get(s.explainTarget(sqlUri)) { it.obj()!! }
        assertEquals("bound", explainedBound.str("state"))
        val preview = get(s.previewStatement(sqlUri, null, Position(0, 3), false)) { it.obj() }
        println("E2E explain: ${troth.jetbrains.protocol.Explain.target(explainedBound).lines().take(2)} preview: ${troth.jetbrains.protocol.Explain.preview(preview).lines().take(2)}")
    }

    /** A * is written out in a SQL file and in a PHP string; one that counts is not. */
    private fun starHalf(s: TrothSession, project: File) {
        fun written(name: String, language: String, text: String): String? {
            val uri = FileUris.fromPath(File(project, "src/$name").absolutePath.replace('\\', '/'))
            s.didOpen(uri, language, 7, text)
            val edit = get(s.writeStarOut(uri, troth.jetbrains.protocol.Positions.positionAt(text, text.indexOf('*')))) { StarEdit.fromJson(it) } ?: return null
            assertEquals(7, edit.version)
            val (range, names) = edit.replacements.single()
            return text.substring(0, troth.jetbrains.protocol.Positions.offsetOf(text, range.start)) + names + text.substring(troth.jetbrains.protocol.Positions.offsetOf(text, range.end))
        }
        val sql = written("star.sql", "sql", "SELECT * FROM Orders o")
        assertTrue("$sql", Regex("SELECT .*\\bId\\b.*\\bTotal\\b.* FROM Orders o", RegexOption.DOT_MATCHES_ALL).matches(sql!!))
        val php = written("star.php", "php", "<?php\n\$sql = 'SELECT * FROM Orders o';\n")
        assertTrue("$php", php!!.contains("Total") && php.endsWith(" FROM Orders o';\n"))
        assertNull(written("count.sql", "sql", "SELECT COUNT(*) FROM Orders o"))
        println("E2E star: $sql")
    }

    private fun disconnectHalf(s: TrothSession, folder: WorkspaceFolder, sqlUri: String) {
        // Disconnect Folder: troth/disconnectFolder where this Troth has it (not in the README yet).
        try {
            val d = get(s.disconnectFolder(folder.uri)) { it.obj() }
            assertEquals("unbound", d.str("state"))
            assertEquals("unbound", get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }.state)
            println("E2E disconnectFolder: ${d.str("state")} (${d.str("reason")})")
        } catch (e: ExecutionException) {
            assertEquals(ResponseError.METHOD_NOT_FOUND, (e.cause as ResponseError).code)
            println("E2E disconnectFolder: not offered by this build (-32601); the plugin then ends its connection instead")
        }
    }

    private fun goneHalf(s: TrothSession, desktop: Process, changes: List<String>, sqlUri: String, proxy: Process) {
        // --- Troth goes away. ----------------------------------------------------
        desktop.destroy()
        desktop.waitFor(10, TimeUnit.SECONDS)
        waitFor("statusChanged not-running") { changes.count { it == "link/not-running" } >= 1 }
        assertEquals("not-running", get(s.status(sqlUri)) { TrothStatus.fromJson(it)!! }.state)
        println("E2E desktop gone: notifications=$changes")

        s.shutdown(5000)
        assertTrue(proxy.waitFor(10, TimeUnit.SECONDS))
        assertEquals("the proxy exits 0 after shutdown", 0, proxy.exitValue())
    }
}
