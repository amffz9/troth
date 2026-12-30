package troth.jetbrains.protocol

import java.nio.file.Path
import java.nio.file.Paths
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ExecutableLocatorTest {
    private val windows = (System.getProperty("os.name") ?: "").startsWith("Windows")
    private val base: Path = Paths.get(System.getProperty("java.io.tmpdir")).toAbsolutePath().resolve("troth-locator")
    private val project = base.resolve("work").resolve("shop")
    private val exe = if (windows) "troth.exe" else "troth"

    private fun locator(env: Map<String, String>, existing: Set<Path>): ExecutableLocator =
        ExecutableLocator({ env[it] }, System.getProperty("os.name"), { it.toAbsolutePath().normalize() in existing })

    private val sep = if (windows) ";" else ":"

    @Test
    fun settingComesFirst() {
        val configured = base.resolve("opt").resolve(exe)
        val l = locator(mapOf("PATH" to base.resolve("bin").toString()), setOf(configured, base.resolve("bin").resolve(exe)))
        assertEquals(ExecutableLocator.Result.Found(configured, "settings"), l.locate(configured.toString(), listOf(project)))
    }

    @Test
    fun thePluginsOwnHelperComesAfterTheSettingAndBeforeAnInstalledTroth() {
        val root = base.resolve("plugins").resolve("troth")
        val bundled = ExecutableLocator.bundledHelper(root, System.getProperty("os.name"), System.getProperty("os.arch"))!!
        val onPath = base.resolve("bin").resolve(exe)
        val configured = base.resolve("opt").resolve(exe)
        val env = mapOf("PATH" to base.resolve("bin").toString())

        val found = locator(env, setOf(bundled, onPath)).locate("", listOf(project), bundled)
        assertEquals(ExecutableLocator.Result.Found(bundled, "plugin"), found)
        assertTrue((found as ExecutableLocator.Result.Found).helper)

        val set = locator(env, setOf(bundled, configured)).locate(configured.toString(), listOf(project), bundled)
        assertEquals(ExecutableLocator.Result.Found(configured, "settings"), set)
        assertTrue(!(set as ExecutableLocator.Result.Found).helper)

        // Without one for this system, an installed Troth is used as before.
        assertEquals(ExecutableLocator.Result.Found(onPath, "PATH"), locator(env, setOf(onPath)).locate("", listOf(project), bundled))
        // One inside an open project is never started.
        val inProject = ExecutableLocator.bundledHelper(project, System.getProperty("os.name"), System.getProperty("os.arch"))!!
        assertTrue(locator(emptyMap(), setOf(inProject)).locate("", listOf(project), inProject) is ExecutableLocator.Result.NotFound)
    }

    @Test
    fun theHelperIsKeptBySystemAndProcessor() {
        val root = Paths.get("plugin")
        assertEquals(root.resolve("bin").resolve("windows-amd64").resolve("troth-editor.exe"), ExecutableLocator.bundledHelper(root, "Windows 11", "amd64"))
        assertEquals(root.resolve("bin").resolve("darwin-arm64").resolve("troth-editor"), ExecutableLocator.bundledHelper(root, "Mac OS X", "aarch64"))
        assertEquals(root.resolve("bin").resolve("linux-amd64").resolve("troth-editor"), ExecutableLocator.bundledHelper(root, "Linux", "x86_64"))
        assertEquals(null, ExecutableLocator.bundledHelper(root, "FreeBSD", "amd64"))
        assertEquals(null, ExecutableLocator.bundledHelper(root, "Linux", "riscv64"))
    }

    @Test
    fun missingSettingIsReportedNotSkipped() {
        val l = locator(mapOf("PATH" to base.resolve("bin").toString()), setOf(base.resolve("bin").resolve(exe)))
        assertTrue(l.locate(base.resolve("nowhere").resolve(exe).toString(), listOf(project)) is ExecutableLocator.Result.NotFound)
        assertTrue(l.locate("relative/$exe", listOf(project)) is ExecutableLocator.Result.NotFound)
    }

    @Test
    fun defaultLocationThenPath() {
        if (!windows) return
        val local = base.resolve("Local")
        val installed = local.resolve("Programs").resolve("Troth").resolve("troth.exe")
        val onPath = base.resolve("bin").resolve("troth.exe")
        val env = mapOf("LOCALAPPDATA" to local.toString(), "ProgramFiles" to base.resolve("PF").toString(), "PATH" to base.resolve("bin").toString())
        assertEquals(ExecutableLocator.Result.Found(installed, "default location"), locator(env, setOf(installed, onPath)).locate("", listOf(project)))
        assertEquals(ExecutableLocator.Result.Found(onPath, "PATH"), locator(env, setOf(onPath)).locate("", listOf(project)))
        val pf = base.resolve("PF").resolve("Troth").resolve("troth.exe")
        assertEquals(ExecutableLocator.Result.Found(pf, "default location"), locator(env, setOf(pf, onPath)).locate(null, listOf(project)))
    }

    @Test
    fun neverLooksInsideTheProject() {
        val inProject = project.resolve("bin").resolve(exe)
        val alsoInProject = project.resolve("vendor").resolve("bin").resolve(exe)
        val env = mapOf(
            "PATH" to listOf(project.resolve("bin").toString(), "vendor${if (windows) "\\" else "/"}bin", ".", "", project.resolve("vendor").resolve("bin").toString()).joinToString(sep),
            "LOCALAPPDATA" to project.toString(), // even a default location inside a project is skipped
        )
        val l = locator(env, setOf(inProject, alsoInProject, project.resolve("Programs").resolve("Troth").resolve("troth.exe")))
        assertTrue(l.locate("", listOf(project)) is ExecutableLocator.Result.NotFound)
        assertTrue("probed ${l.probed}", l.probed.none { it.toAbsolutePath().normalize().startsWith(project) })
        assertTrue(l.probed.none { !it.isAbsolute })
        // A configured path inside a project is refused as well.
        val l2 = locator(env, setOf(inProject))
        assertTrue(l2.locate(inProject.toString(), listOf(project)) is ExecutableLocator.Result.NotFound)
        assertTrue(l2.probed.isEmpty())
    }
}

class StatusTextTest {
    @Test
    fun namesTheDialectChosenWithoutADatabase() {
        val status = TrothStatus.fromJson(mapOf("state" to "not-running", "dialect" to mapOf("name" to "PostgreSQL", "from" to "the folder reports")))!!
        assertEquals("Troth · not running · PostgreSQL", StatusText.widget(status))
        assertTrue(StatusText.tooltip(status).contains("reads its SQL as PostgreSQL, chosen for the folder reports"))
        assertEquals(StatusText.advice(s("not-running")), StatusText.tooltip(s("not-running")))
    }

    private fun s(state: String, name: String? = null, freshness: String? = null, reason: String = "") =
        TrothStatus(state = state, reason = reason, target = name?.let { TrothStatus.Target("p", "d", "Local SQL", it, true, emptyList()) }, freshness = freshness)

    @Test
    fun widgetWordsPerState() {
        val expected = mapOf(
            s("bound", "Billing", "current") to "Troth · Billing",
            s("bound", "Billing", "stale") to "Troth · Billing (stale)",
            s("bound", "Billing", "partial") to "Troth · Billing (partial)",
            s("bound", "Billing", "not-read") to "Troth · Billing (not read)",
            s("not-running") to "Troth · not running",
            s("unsupported") to "Troth",
            s("no-root") to "Troth",
            s("unmapped") to "Troth · connect workspace",
            s("unbound") to "Troth · not connected",
            s("no-target") to "Troth · not connected",
            s("pending") to "Troth · approve in Troth",
            s("rules-unknown") to "Troth · reading rules",
            s("rules-invalid") to "Troth · rule file problem",
            s("suspended") to "Troth · review rules",
            s("unbound-alias") to "Troth · alias needs a target",
            s("unavailable") to "Troth · unavailable",
            s("restart-needed") to "Troth · restart needed",
            s(TrothStatus.NOT_FOUND) to "Troth · not installed",
            s(TrothStatus.DISCONNECTED) to "Troth · disconnected",
        )
        for ((status, text) in expected) assertEquals(status.state, text, StatusText.widget(status))
    }

    @Test
    fun adviceFollowsTheReadmeTable() {
        assertEquals("Approve this folder in Troth.", StatusText.advice(s("pending")))
        assertTrue(StatusText.isQuiet(true, s("unbound")))
        assertFalse(StatusText.isQuiet(true, s("pending")))
        assertFalse(StatusText.isQuiet(false, s("unbound")))
        assertTrue(StatusText.advice(s("unbound")).contains("Connect Folder"))
        assertTrue(StatusText.advice(s("not-running")).startsWith("Troth is not running"))
        assertTrue(StatusText.advice(s("rules-invalid", reason = "line 3: bad")).endsWith("line 3: bad"))
        assertTrue(StatusText.advice(s("suspended")).contains("review it in Troth"))
        assertEquals("Names come from Local SQL / Billing, read-only. The names may have changed since Troth read them.", StatusText.advice(s("bound", "Billing", "stale")))
    }

    @Test
    fun readsTheStatusAnswer() {
        val json = Json.parse("""{"state":"bound","reason":"r","action":"none","root":"f:/repo","rootLabel":"F:\\repo","file":"a.php","language":"php",
            "target":{"profile":"p1","database":"d1","connection":"Local SQL","databaseName":"Billing","readOnly":true,"also":["d2"]},
            "catalog":{"freshness":"stale","notes":["old"]}}""")
        val s = TrothStatus.fromJson(json)!!
        assertEquals("Billing", s.target?.databaseName)
        assertEquals(listOf("d2"), s.target?.also)
        assertEquals("stale", s.freshness)
        assertEquals(listOf("old"), s.notes)
    }
}

class CompletionModelTest {
    @Test
    fun readsItemsAsTrothSendsThem() {
        val json = Json.parse("""{"isIncomplete":false,"items":[{"label":"PlacedAt","kind":5,"detail":"datetime2 · Billing.dbo.Orders · stale",
            "labelDetails":{"detail":" datetime2","description":"Billing.dbo.Orders (stale)"},"sortText":"0000","filterText":"PlacedAt",
            "textEdit":{"range":{"start":{"line":1,"character":17},"end":{"line":1,"character":17}},"newText":"PlacedAt"},
            "data":{"origin":"Billing.dbo.Orders","freshness":"stale","type":"datetime2"}}]}""")
        val a = CompletionAnswer.fromJson(json)
        val item = a.items.single()
        assertEquals(" datetime2", item.tailText)
        assertEquals("Billing.dbo.Orders (stale)", item.typeText)
        assertEquals(Range(Position(1, 17), Position(1, 17)), item.edit?.range)
        assertFalse(a.isIncomplete)
        // A late answer.
        assertTrue(CompletionAnswer.fromJson(Json.parse("""{"isIncomplete":true,"items":[]}""")).isIncomplete)
    }

    @Test
    fun restoresThenAppliesTheServerEdit() {
        val original = "\$s = \"SELECT o. FROM t\";"
        val caret = original.indexOf("o.") + 2
        // The IDE replaced a typed prefix "Tot" with the lookup string "Total$".
        val typed = original.substring(0, caret) + "Tot" + original.substring(caret)
        val now = typed.substring(0, caret) + "Total\$" + typed.substring(caret + 3)
        val restore = EditPlan.restore(original, now, caret, caret + "Total\$".length)
        assertEquals("", restore)
        val restored = now.substring(0, caret) + restore + now.substring(caret + "Total\$".length)
        assertEquals(original, restored)
        assertEquals("\$s = \"SELECT o.Total\\\$ FROM t\";", EditPlan.apply(restored, caret, caret, "Total\\\$"))
        // A change elsewhere means the edit no longer applies.
        assertNull(EditPlan.restore(original, "x$now", caret + 1, caret + 7))
    }
}

class SmallPartsTest {
    @Test
    fun fileUris() {
        assertEquals("file:///C:/work/shop/a.php", FileUris.fromPath("C:/work/shop/a.php"))
        assertEquals("file:///C:/My%20Repo/%C3%A9.sql", FileUris.fromPath("C:/My Repo/é.sql"))
        assertEquals("file:///home/me/repo/a.php", FileUris.fromPath("/home/me/repo/a.php"))
        assertEquals("file://wsl.localhost/Ubuntu/home/me/repo", FileUris.fromPath("//wsl.localhost/Ubuntu/home/me/repo"))
    }

    @Test
    fun markdownOfTheHover() {
        val html = Markdown.toHtml("**PlacedAt** `datetime2` · column of Billing.dbo.Orders\n\nnot null  \nkey <1>\n\nLocal SQL · Billing · read-only")
        assertEquals("<p><b>PlacedAt</b> <code>datetime2</code> · column of Billing.dbo.Orders</p><p>not null<br>key &lt;1&gt;</p><p>Local SQL · Billing · read-only</p>", html)
        assertEquals("x" to true, Markdown.hoverText(mapOf("contents" to mapOf("kind" to "markdown", "value" to "x"))))
        assertNull(Markdown.hoverText(null))
    }

    @Test
    fun builders() {
        assertEquals(
            listOf(TrothOptions.Builder("where", 0, "condition"), TrothOptions.Builder("from", 0, "table")),
            TrothOptions.parseBuilders("where:0:condition\n bad line\nfrom : 0 : table\nx:-1:raw\ny:1:sql"),
        )
    }

    @Test
    fun explainText() {
        val text = Explain.target(Json.parse("""{"state":"bound","reason":"","action":"none","file":"src/Repository/OrderRepository.php","rootLabel":"F:\\shop",
            "target":{"profile":"p","database":"d","connection":"Local SQL","databaseName":"Billing","readOnly":true,"also":[]},
            "catalog":{"freshness":"current","notes":[]},
            "candidates":[{"source":"shared","alias":"billing","pattern":"src/Repository/**","line":3,"won":true,"reason":"last matching glob"},
                          {"source":"folder","won":false,"reason":"overridden"}],
            "rules":{"fingerprint":"x","reviewed":true,"missing":false,"aliases":[],"paths":[]}}"""))
        assertTrue(text, text.contains("→ src/Repository/**  →  billing  (line 3)  last matching glob"))
        assertTrue(text, text.contains("Rule file .troth/scope.toml: reviewed in Troth"))
        assertTrue(text, text.startsWith("src/Repository/OrderRepository.php in F:\\shop"))
    }
}
