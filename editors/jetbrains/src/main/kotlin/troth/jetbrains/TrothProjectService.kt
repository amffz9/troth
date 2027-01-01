package troth.jetbrains

import com.intellij.codeInsight.daemon.DaemonCodeAnalyzer
import com.intellij.ide.plugins.PluginManagerCore
import com.intellij.openapi.Disposable
import com.intellij.openapi.application.ApplicationInfo
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.application.ApplicationNamesInfo
import com.intellij.openapi.application.ReadAction
import com.intellij.openapi.components.Service
import com.intellij.openapi.diagnostic.logger
import com.intellij.openapi.editor.Document
import com.intellij.openapi.editor.EditorFactory
import com.intellij.openapi.editor.event.DocumentEvent
import com.intellij.openapi.editor.event.DocumentListener
import com.intellij.openapi.extensions.PluginId
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.fileEditor.FileEditorManagerEvent
import com.intellij.openapi.fileEditor.FileEditorManagerListener
import com.intellij.openapi.progress.ProcessCanceledException
import com.intellij.openapi.progress.ProgressManager
import com.intellij.openapi.project.Project
import com.intellij.openapi.roots.ModuleRootEvent
import com.intellij.openapi.roots.ModuleRootListener
import com.intellij.openapi.roots.ProjectRootManager
import com.intellij.openapi.util.Disposer
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.vfs.VirtualFileManager
import com.intellij.openapi.vfs.newvfs.BulkFileListener
import com.intellij.openapi.vfs.newvfs.events.VFileDeleteEvent
import com.intellij.openapi.vfs.newvfs.events.VFileEvent
import com.intellij.openapi.vfs.newvfs.events.VFileMoveEvent
import com.intellij.openapi.vfs.newvfs.events.VFilePropertyChangeEvent
import com.intellij.util.concurrency.AppExecutorUtil
import com.intellij.util.messages.Topic
import java.nio.charset.StandardCharsets
import java.nio.file.Path
import java.nio.file.Paths
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutionException
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import troth.jetbrains.actions.TrothNotify
import troth.jetbrains.highlight.TrothColours
import troth.jetbrains.protocol.CompletionAnswer
import troth.jetbrains.protocol.ConnectionClosed
import troth.jetbrains.protocol.ExecutableLocator
import troth.jetbrains.protocol.JsonRpc
import troth.jetbrains.protocol.Positions
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.StatusText
import troth.jetbrains.protocol.TrothSession
import troth.jetbrains.protocol.TrothStatus
import troth.jetbrains.protocol.WorkspaceFolder
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/** Something about Troth's status changed for this project; ask [TrothProjectService.statusOf]. */
fun interface TrothStatusListener {
    fun statusChanged()

    companion object {
        val TOPIC = Topic.create("Troth status", TrothStatusListener::class.java)
    }
}

/**
 * One `troth editor` process per project. It holds the open SQL and program
 * documents in sync from the editor's in-memory text (unsaved text counts),
 * sends each folder's `.troth/scope.toml`, and answers the plugin's
 * questions. Document text is never logged; only the process sees it.
 */
@Service(Service.Level.PROJECT)
class TrothProjectService(private val project: Project) : Disposable {
    private val log = logger<TrothProjectService>()

    private class OpenDoc(val file: VirtualFile, val document: Document, val language: String, var version: Int)

    /** Guards the order of what is sent about documents. */
    private val docLock = Any()
    private val open = ConcurrentHashMap<String, OpenDoc>()
    private val statuses = ConcurrentHashMap<String, TrothStatus>()
    private val folderStatuses = ConcurrentHashMap<String, TrothStatus>()

    @Volatile private var session: TrothSession? = null
    @Volatile private var process: Process? = null
    @Volatile private var starting = false
    @Volatile private var disposed = false
    @Volatile private var disconnected = false
    @Volatile private var folders: List<WorkspaceFolder> = emptyList()
    private val colours = TrothColours(project, this)
    private val exits = ArrayDeque<Long>()
    @Volatile private var lastRestartAsked = 0L

    /** Whether the link was ever wanted. Until then, no file Troth reads was open, and nothing is known about Troth. */
    @Volatile var wasStarted = false
        private set

    /** The state of the link itself, when there is no file status to show. */
    @Volatile var linkStatus: TrothStatus = TrothStatus.local(TrothStatus.STARTING, "")
        private set

    /** For tests: the command to run instead of the located program. */
    @Volatile var commandOverride: List<String>? = null

    init {
        val bus = project.messageBus.connect(this)
        bus.subscribe(FileEditorManagerListener.FILE_EDITOR_MANAGER, object : FileEditorManagerListener {
            override fun fileOpened(source: FileEditorManager, file: VirtualFile) {
                if (TrothFiles.isTrothFile(file)) {
                    track(file)
                    ensureStarted()
                }
            }

            override fun fileClosed(source: FileEditorManager, file: VirtualFile) {
                if (source.isFileOpen(file)) return
                untrack(file)
                publish()
            }

            override fun selectionChanged(event: FileEditorManagerEvent) {
                event.newFile?.let { if (TrothFiles.isTrothFile(it)) refreshStatus(it) }
                publish()
            }
        })
        bus.subscribe(VirtualFileManager.VFS_CHANGES, object : BulkFileListener {
            override fun after(events: List<VFileEvent>) = filesChanged(events)
        })
        bus.subscribe(ModuleRootListener.TOPIC, object : ModuleRootListener {
            override fun rootsChanged(event: ModuleRootEvent) = rootsChanged()
        })
        ApplicationManager.getApplication().messageBus.connect(this).subscribe(TrothSettingsListener.TOPIC, TrothSettingsListener { before, after ->
            when {
                before.executablePath != after.executablePath || before.demo != after.demo || before.spaceTrigger != after.spaceTrigger -> restart()
                before.builders != after.builders || before.fullNames != after.fullNames || before.dialects != after.dialects ->
                    session?.configure(TrothSettings.get().options())?.whenComplete { _, _ -> if (before.dialects != after.dialects) refreshAll() }
            }
            if (before.colour != after.colour || before.dialects != after.dialects) colourOpen()
        })
        EditorFactory.getInstance().eventMulticaster.addDocumentListener(object : DocumentListener {
            override fun documentChanged(event: DocumentEvent) = changed(event)
        }, this)
    }

    // --- lifecycle -----------------------------------------------------------

    val isReady: Boolean get() = session?.rpc?.isClosed == false

    val isDisconnected: Boolean get() = disconnected

    /** Starts the proxy unless it runs, is starting, or the user disconnected this project. */
    fun ensureStarted() {
        if (disposed || disconnected || starting || isReady) return
        wasStarted = true
        AppExecutorUtil.getAppExecutorService().execute { start() }
    }

    private fun start() {
        synchronized(this) {
            if (disposed || disconnected || starting || isReady) return
            starting = true
        }
        try {
            setLink(TrothStatus.local(TrothStatus.STARTING, "Starting Troth's editor link."))
            val command = commandOverride ?: run {
                val settings = TrothSettings.get()
                when (val found = locateProgram()) {
                    is ExecutableLocator.Result.NotFound -> {
                        setLink(TrothStatus.local(TrothStatus.NOT_FOUND, found.reason))
                        return
                    }
                    is ExecutableLocator.Result.Found -> {
                        // A plugin unpacked from a zip made on Windows has lost the mark that the program can be run.
                        if (found.helper) found.path.toFile().setExecutable(true)
                        listOf(found.path.toString()) + (if (found.helper) emptyList() else listOf("editor")) + if (settings.demo) listOf("--demo") else emptyList()
                    }
                }
            }
            val currentFolders = computeFolders()
            folders = currentFolders
            val pb = ProcessBuilder(command).redirectError(ProcessBuilder.Redirect.DISCARD)
            workingDirectory(currentFolders)?.let { pb.directory(it.toFile()) }
            val p = pb.start()
            process = p
            val s = TrothSession(p.inputStream, p.outputStream, object : TrothSession.Listener {
                override fun statusChanged(reason: String?, state: String?, message: String?) = onStatusChanged(state, message)
                override fun closed() = onClosed()
            }).start()
            val app = ApplicationInfo.getInstance()
            val client = ApplicationNamesInfo.getInstance().fullProductName + " " + app.fullVersion
            s.initialize(ProcessHandle.current().pid(), client, pluginVersion(), currentFolders, TrothSettings.get().options())
            p.onExit().thenRun { onExit(p) }
            // Publish on the UI thread, where documents change: nothing about a
            // document is sent before its didOpen.
            ApplicationManager.getApplication().invokeLater({ publishSession(s) }, project.disposed)
        } catch (e: Exception) {
            log.info("Troth editor link did not start: ${e.javaClass.simpleName}")
            process?.destroy()
            setLink(TrothStatus.local(TrothStatus.STOPPED, "The Troth editor link did not start."))
        } finally {
            starting = false
        }
    }

    private fun publishSession(s: TrothSession) {
        if (disposed || disconnected || s.rpc.isClosed) return
        ReadAction.runBlocking<RuntimeException> {
            synchronized(docLock) {
                session = s
                for (f in folders) s.rules(f.uri, readRules(f))
                // Files opened while starting, and any open now.
                for (file in OpenFiles.of(project).openFiles) if (TrothFiles.isTrothFile(file)) trackLocked(file)
                for ((uri, d) in open) s.didOpen(uri, d.language, d.version, d.document.text)
            }
        }
        colourOpen()
        setLink(TrothStatus.local(s.linkState, s.linkMessage))
        refreshAll()
    }

    private fun onStatusChanged(state: String?, message: String?) {
        val s = session ?: return
        if (state != null) setLink(TrothStatus.local(state, message ?: ""))
        // Only the proxy of Troth 0.5.1 or older says this: a newer one offers everything from the start.
        if (state == "restart-needed") {
            val now = System.currentTimeMillis()
            if (now - lastRestartAsked > 30_000) {
                lastRestartAsked = now
                restart()
                return
            }
        }
        if (state == "not-running") forgetStatuses()
        if (s === session) {
            refreshAll()
            // An approval, a database read again, Troth coming or going: the
            // names Troth colours and warns of may be others now.
            ApplicationManager.getApplication().invokeLater({
                colourOpen()
                DaemonCodeAnalyzer.getInstance(project).restart()
            }, project.disposed)
        }
    }

    private fun onClosed() {
        synchronized(docLock) { session = null }
        forgetStatuses()
        publish()
    }

    private fun onExit(p: Process) {
        if (p !== process || disposed || disconnected) return
        process = null
        synchronized(docLock) { session = null }
        val now = System.currentTimeMillis()
        val recent = synchronized(exits) {
            exits.addLast(now)
            while (exits.isNotEmpty() && now - exits.first() > 60_000) exits.removeFirst()
            exits.size
        }
        if (recent <= 3) {
            setLink(TrothStatus.local(TrothStatus.STARTING, "Restarting Troth's editor link."))
            AppExecutorUtil.getAppScheduledExecutorService().schedule({ ensureStarted() }, 2L * recent, TimeUnit.SECONDS)
        } else {
            setLink(TrothStatus.local(TrothStatus.STOPPED, "The Troth editor link stopped several times. Use Troth › Restart Connection."))
        }
    }

    /** Stops the proxy and starts it again. */
    fun restart() {
        AppExecutorUtil.getAppExecutorService().execute {
            stop()
            synchronized(exits) { exits.clear() }
            ensureStarted()
        }
    }

    /** Stops the proxy now and waits for it. For tests. */
    fun stopNow() = stop()

    private fun stop() {
        val s = synchronized(docLock) { session.also { session = null } }
        val p = process
        process = null
        forgetStatuses()
        try {
            s?.shutdown()
        } finally {
            p?.let { if (!it.waitFor(2, TimeUnit.SECONDS)) it.destroy() }
        }
    }

    /** Disconnect Folder: the proxy ends, so Troth drops this editor's documents and requests. */
    fun disconnect() {
        disconnected = true
        AppExecutorUtil.getAppExecutorService().execute {
            stop()
            setLink(TrothStatus.local(TrothStatus.DISCONNECTED, ""))
        }
    }

    fun connect() {
        disconnected = false
        synchronized(exits) { exits.clear() }
        ensureStarted()
    }

    override fun dispose() {
        disposed = true
        val s = session
        val p = process
        session = null
        process = null
        if (s != null || p != null) {
            AppExecutorUtil.getAppExecutorService().execute {
                try {
                    s?.shutdown(500)
                } finally {
                    p?.let { if (!it.waitFor(1, TimeUnit.SECONDS)) it.destroy() }
                }
            }
        }
    }

    // --- folders and rules ---------------------------------------------------

    private fun projectRoots(): List<Path> = ReadAction.computeBlocking<List<Path>, RuntimeException> {
        val roots = ProjectRootManager.getInstance(project).contentRoots.filter { it.isInLocalFileSystem }.map { it.path }.toMutableList()
        project.basePath?.let { roots += it }
        roots.mapNotNull { runCatching { Paths.get(it) }.getOrNull() }
    }

    /** The project's content roots on disk, outermost only; the project folder when there are none. */
    private fun computeFolders(): List<WorkspaceFolder> = ReadAction.computeBlocking<List<WorkspaceFolder>, RuntimeException> {
        val roots = ProjectRootManager.getInstance(project).contentRoots.filter { it.isInLocalFileSystem && it.isDirectory }
        var paths = roots.map { it.path.trimEnd('/') }.distinct()
        if (paths.isEmpty()) project.basePath?.let { paths = listOf(it.trimEnd('/')) }
        val outer = paths.filter { p -> paths.none { q -> q != p && p.startsWith("$q/") } }.sorted()
        outer.map { WorkspaceFolder(troth.jetbrains.protocol.FileUris.fromPath(it), it.substringAfterLast('/')) }
    }

    private fun workingDirectory(folders: List<WorkspaceFolder>): Path? {
        // The proxy learns a WSL distribution from its working folder; nothing in it is read.
        val first = folders.firstOrNull()?.uri ?: return Paths.get(System.getProperty("user.home"))
        return if (first.startsWith("file://wsl.localhost/", true) || first.startsWith("file://wsl\$/", true)) {
            runCatching { Paths.get(java.net.URI(first)) }.getOrNull()
        } else {
            Paths.get(System.getProperty("user.home"))
        }
    }

    /** The saved `.troth/scope.toml` of a folder, or null when there is none. */
    private fun readRules(folder: WorkspaceFolder): String? {
        val path = runCatching { Paths.get(java.net.URI(folder.uri)) }.getOrNull() ?: return null
        val file = LocalFileSystem.getInstance().findFileByNioFile(path.resolve(".troth").resolve("scope.toml")) ?: return null
        if (file.isDirectory || !file.isValid) return null
        return try {
            val bytes = file.contentsToByteArray()
            // Troth refuses more than 256 KiB; send just enough for it to say so.
            val limit = 256 * 1024 + 1
            String(if (bytes.size > limit) bytes.copyOf(limit) else bytes, StandardCharsets.UTF_8)
        } catch (_: Exception) {
            null
        }
    }

    /** The project's folders, also before the link is started. Starts nothing. */
    fun workspaceFolders(): List<WorkspaceFolder> = if (isReady) folders else computeFolders()

    /** The workspace folder that is or holds the file or folder at [uri], or null. */
    fun folderOf(uri: String): WorkspaceFolder? = folders.find { holds(it, uri) }

    private fun holds(folder: WorkspaceFolder, uri: String) = uri == folder.uri || uri.startsWith(folder.uri.trimEnd('/') + "/")

    /** The workspace folder holding [file], or the first one. */
    fun folderFor(file: VirtualFile?): WorkspaceFolder? {
        val all = folders.ifEmpty { computeFolders() }
        if (file == null) return all.firstOrNull()
        val uri = TrothFiles.uri(file)
        return all.filter { uri.startsWith(it.uri.trimEnd('/') + "/", ignoreCase = true) }.maxByOrNull { it.uri.length } ?: all.firstOrNull()
    }

    /** The program to talk to: the user's setting, else the plugin's own troth-editor, else an installed Troth. */
    private fun locateProgram(): ExecutableLocator.Result {
        val pluginRoot = PluginManagerCore.getPlugin(PluginId.getId(PLUGIN_ID))?.pluginPath
        val bundled = pluginRoot?.let { ExecutableLocator.bundledHelper(it, System.getProperty("os.name") ?: "", System.getProperty("os.arch") ?: "") }
        return ExecutableLocator.system().locate(TrothSettings.get().executablePath, projectRoots(), bundled)
    }

    /**
     * Starts the Troth program, and tells why if it could not. The proxy
     * does it: it knows where Troth ran from last, which the plugin does not.
     * A proxy of an older Troth does not know the request, and that Troth is
     * then started as the program the proxy is. [failed] is called when it
     * did not start, after the user was told.
     */
    fun launchTroth(warn: (String) -> Unit, failed: () -> Unit = {}) {
        val tell = { why: String ->
            warn(why)
            failed()
        }
        val s = session ?: return tell(startInstalledTroth() ?: return)
        s.startProgram().future.whenComplete { answer, error ->
            val result = if (error == null) answer.obj() else null
            when {
                result == null -> startInstalledTroth()?.let(tell)
                result["started"] == true -> Unit
                result["notInstalled"] == true -> {
                    TrothNotify.getTroth(project, result.str("reason") ?: COULD_NOT_START)
                    failed()
                }
                else -> tell(result.str("reason") ?: COULD_NOT_START)
            }
        }
    }

    /**
     * Does [then] once the link is up: at once if it is, else after starting
     * it, as with no SQL file open it has not been needed. Says through [tell]
     * why there is none. Troth itself is not started. [then] may run on any
     * thread.
     */
    fun whenLinked(tell: (String) -> Unit, then: (TrothSession) -> Unit) {
        session()?.let { return then(it) }
        if (hasNoLinkToCome()) return tell(StatusText.advice(linkStatus))
        AppExecutorUtil.getAppExecutorService().execute {
            // The link's state is known a moment after the session.
            waitWhile { (session == null || linkStatus.state == TrothStatus.STARTING) && !hasNoLinkToCome() }
            val now = session
            when {
                disposed -> Unit
                now != null -> then(now)
                else -> tell(StatusText.advice(linkStatus))
            }
        }
    }

    private fun hasNoLinkToCome() = disconnected || linkStatus.state == TrothStatus.NOT_FOUND || linkStatus.state == TrothStatus.STOPPED

    /** Waits, for as long as starting a program may take. */
    private fun waitWhile(condition: () -> Boolean) {
        val until = System.currentTimeMillis() + START_WAIT_MILLIS
        while (condition() && !disposed && System.currentTimeMillis() < until) Thread.sleep(START_POLL_MILLIS)
    }

    /**
     * Does [then] once Troth runs: at once if it does, else after starting it
     * and waiting until the proxy has reached it. Says through [tell] why
     * Troth did not come. For what the user asks of Troth by hand, such as
     * Connect Folder; [then] may run on any thread.
     */
    fun whenTrothRuns(tell: (String) -> Unit, then: (TrothSession) -> Unit) = whenLinked(tell) { s ->
        if (linkStatus.state == "not-running") startTrothFirst(tell, then) else then(s)
    }

    private fun startTrothFirst(tell: (String) -> Unit, then: (TrothSession) -> Unit) {
        AppExecutorUtil.getAppExecutorService().execute {
            val failed = java.util.concurrent.atomic.AtomicBoolean()
            launchTroth(tell) { failed.set(true) }
            waitWhile { linkStatus.state != "running" && !failed.get() }
            val now = session
            when {
                failed.get() || disposed -> Unit
                now != null && linkStatus.state == "running" -> then(now)
                else -> tell("Troth did not start in time. Start it, then try again.")
            }
        }
    }

    /** Starts an installed Troth; returns why not, or null when it started. */
    private fun startInstalledTroth(): String? {
        val settings = TrothSettings.get()
        return when (val found = locateProgram()) {
            is ExecutableLocator.Result.NotFound -> found.reason
            is ExecutableLocator.Result.Found -> try {
                if (found.helper) return COULD_NOT_START // troth-editor is not Troth
                ProcessBuilder(listOf(found.path.toString()) + if (settings.demo) listOf("--demo") else emptyList())
                    .directory(Paths.get(System.getProperty("user.home")).toFile())
                    .redirectOutput(ProcessBuilder.Redirect.DISCARD)
                    .redirectError(ProcessBuilder.Redirect.DISCARD)
                    .start()
                null
            } catch (e: Exception) {
                COULD_NOT_START
            }
        }
    }

    /** Sends every folder's rule file again. */
    fun sendRules() {
        val s = session ?: return
        AppExecutorUtil.getAppExecutorService().execute {
            ReadAction.runBlocking<RuntimeException> { for (f in folders) s.rules(f.uri, readRules(f)) }
        }
    }

    private fun filesChanged(events: List<VFileEvent>) {
        var rules = false
        for (e in events) {
            if (e.path.contains("/.troth")) rules = true
            when (e) {
                is VFileDeleteEvent -> untrack(e.file)
                is VFileMoveEvent -> reopen(e.file)
                is VFilePropertyChangeEvent -> if (e.propertyName == VirtualFile.PROP_NAME) reopen(e.file)
            }
        }
        if (rules) sendRules()
    }

    private fun rootsChanged() {
        val s = session ?: return publish()
        AppExecutorUtil.getAppExecutorService().execute {
            val now = computeFolders()
            val before = folders
            if (now == before) return@execute
            folders = now
            s.foldersChanged(now - before.toSet(), before - now.toSet())
            ReadAction.runBlocking<RuntimeException> { for (f in now - before.toSet()) s.rules(f.uri, readRules(f)) }
            refreshAll()
        }
    }

    // --- documents -----------------------------------------------------------

    private fun track(file: VirtualFile) {
        ReadAction.runBlocking<RuntimeException> {
            synchronized(docLock) {
                val (uri, d) = trackLocked(file) ?: return@synchronized
                val s = session ?: return@synchronized
                s.didOpen(uri, d.language, d.version, d.document.text)
                colours.colour(s, uri, d.file, d.document)
            }
        }
    }

    /** Colours every open document again: the connection is new, or the setting changed. */
    private fun colourOpen() {
        val s = session ?: return
        for ((uri, d) in open) colours.colour(s, uri, d.file, d.document)
    }

    private fun trackLocked(file: VirtualFile): Pair<String, OpenDoc>? {
        val lang = TrothFiles.languageOf(file) ?: return null
        if (!file.isInLocalFileSystem) return null
        val uri = TrothFiles.uri(file)
        if (open.containsKey(uri)) return null
        val document = FileDocumentManager.getInstance().getDocument(file) ?: return null
        val d = OpenDoc(file, document, lang, 1)
        open[uri] = d
        return uri to d
    }

    private fun untrack(file: VirtualFile) {
        synchronized(docLock) {
            val gone = open.entries.filter { it.value.file == file }.map { it.key }
            for (uri in gone) {
                open.remove(uri)
                statuses.remove(uri)
                session?.didClose(uri)
            }
        }
    }

    private fun reopen(file: VirtualFile) {
        val wasOpen = open.values.any { it.file == file }
        if (!wasOpen) return
        untrack(file)
        if (OpenFiles.of(project).isFileOpen(file)) track(file)
    }

    /** The address Troth knows an open file by, or null if Troth does not have it. */
    fun uriIfOpen(file: VirtualFile): String? = TrothFiles.uri(file).takeIf { open.containsKey(it) }

    /** The version of the document at [uri] as last sent to Troth, or null if Troth does not have it. Ask on the UI thread, where it changes. */
    fun versionOf(uri: String): Int? = open[uri]?.version

    /** Makes sure Troth has the document of [file], and returns its URI. */
    fun ensureOpen(file: VirtualFile): String? {
        if (!TrothFiles.isTrothFile(file)) return null
        val uri = TrothFiles.uri(file)
        if (!open.containsKey(uri)) track(file)
        return if (open.containsKey(uri)) uri else null
    }

    private fun changed(event: DocumentEvent) {
        if (open.isEmpty()) return
        val doc = event.document
        synchronized(docLock) {
            val entry = open.entries.firstOrNull { it.value.document === doc } ?: return
            val d = entry.value
            d.version++
            val s = session ?: return
            // The range is in the text before the change; the text before the offset did not change.
            val start = TrothFiles.position(doc, event.offset)
            val range = Positions.rangeBeforeChange(start, event.oldFragment)
            s.didChange(entry.key, d.version, range, event.newFragment.toString())
            colours.colour(s, entry.key, d.file, d.document)
        }
    }

    // --- status --------------------------------------------------------------

    private fun setLink(s: TrothStatus) {
        linkStatus = s
        publish()
    }

    private fun publish() {
        if (disposed) return
        ApplicationManager.getApplication().invokeLater({ project.messageBus.syncPublisher(TrothStatusListener.TOPIC).statusChanged() }, project.disposed)
    }

    /** The status of [file] as last heard, or the link's own state. */
    fun statusOf(file: VirtualFile?): TrothStatus {
        if (disconnected) return TrothStatus.local(TrothStatus.DISCONNECTED, "")
        if (file == null || !TrothFiles.isTrothFile(file)) return TrothStatus.local(TrothStatus.NO_FILE, "Troth reads SQL files, and SQL in the strings of a program.")
        val local = linkStatus
        if (!isReady) return local
        return statuses[TrothFiles.uri(file)] ?: if (local.state == "running") TrothStatus.local(TrothStatus.STARTING, "") else local
    }

    /** The state of the whole project's link, or null while nothing has asked for one. */
    fun projectStatus(): TrothStatus? = when {
        disconnected -> TrothStatus.local(TrothStatus.DISCONNECTED, "")
        wasStarted -> linkStatus
        else -> null
    }

    /** The status of each open file in [folder], as [statusOf] gives it. Troth is not asked. */
    fun statusesIn(folder: WorkspaceFolder): List<TrothStatus> = open.filterKeys { holds(folder, it) }.values.map { statusOf(it.file) }

    /** An open file of [folder] that Troth reads, the selected one before others, or null. */
    fun openFileIn(folder: WorkspaceFolder): VirtualFile? {
        val editors = OpenFiles.of(project)
        return (editors.selectedFiles.asSequence() + editors.openFiles).firstOrNull { TrothFiles.isTrothFile(it) && holds(folder, TrothFiles.uri(it)) }
    }

    fun refreshStatus(file: VirtualFile) {
        if (session == null) return ensureStarted()
        val uri = ensureOpen(file) ?: return
        askStatus({ it.status(uri) }) { status -> if (open.containsKey(uri)) statuses[uri] = status }
    }

    /** What [folder] has as a whole, as last heard; null when that is not known, as with a Troth that knows only files. */
    fun statusOfFolder(folder: WorkspaceFolder): TrothStatus? = if (disconnected) null else folderStatuses[folder.uri]

    private fun refreshFolder(folder: WorkspaceFolder) = askStatus({ it.statusOfFolder(folder.uri) }) { status ->
        if (status.state in SAYING_NOTHING_OF_A_FOLDER) folderStatuses.remove(folder.uri) else folderStatuses[folder.uri] = status
    }

    /** Sends [request] for a status and gives the answer to [heard]; asks again when the answer came too late or the rules were missing. */
    private fun askStatus(request: (TrothSession) -> JsonRpc.Request, attempt: Int = 0, heard: (TrothStatus) -> Unit) {
        val s = session ?: return
        fun askAgain(afterMillis: Long) {
            if (attempt < 3) AppExecutorUtil.getAppScheduledExecutorService().schedule({ askStatus(request, attempt + 1, heard) }, afterMillis, TimeUnit.MILLISECONDS)
        }
        request(s).future.whenComplete { result, error ->
            val cause = (error as? ExecutionException)?.cause ?: error
            when {
                error == null -> TrothStatus.fromJson(result)?.let { status ->
                    heard(status)
                    if (status.state == "rules-unknown" && attempt == 0) sendRules()
                    publish()
                    if (status.state == "rules-unknown") askAgain(300)
                }
                // A late answer: ask again.
                cause is ResponseError && cause.code == ResponseError.CONTENT_MODIFIED -> askAgain(200)
            }
        }
    }

    private fun forgetStatuses() {
        statuses.clear()
        folderStatuses.clear()
    }

    /** Asks again for the status of every open document and every folder. */
    fun refreshOpen() = refreshAll()

    private fun refreshAll() {
        statuses.clear()
        for (d in open.values.toList()) refreshStatus(d.file)
        for (f in folders) refreshFolder(f)
        publish()
    }

    // --- requests ------------------------------------------------------------

    /** The running session, starting one if needed; null while there is none. */
    fun session(): TrothSession? = session ?: run {
        ensureStarted()
        null
    }

    /**
     * Asks for completion at [ctx] and waits, giving way to cancellation.
     * Returns null when Troth is not connected or the answer did not come in
     * time; an empty answer when Troth has nothing.
     */
    fun complete(ctx: HostContext, invoked: Boolean, timeoutMillis: Long = 5000): CompletionAnswer? {
        val s = session() ?: return null
        val (uri, position) = ReadAction.computeBlocking<Pair<String?, troth.jetbrains.protocol.Position>, RuntimeException> {
            ensureOpen(ctx.file) to TrothFiles.position(ctx.document, ctx.offset)
        }
        if (uri == null) return null
        repeat(2) {
            val answer = CompletionAnswer.fromJson(await(s.completion(uri, position, invoked), timeoutMillis) ?: return null)
            // A late answer is empty and incomplete: Troth says ask again.
            if (!(answer.isIncomplete && answer.items.isEmpty())) return answer
        }
        return CompletionAnswer.EMPTY
    }

    /** Waits for an answer under a progress indicator; cancellation is passed on to Troth. */
    fun await(request: JsonRpc.Request, timeoutMillis: Long): Any? {
        val deadline = System.currentTimeMillis() + timeoutMillis
        while (true) {
            try {
                ProgressManager.checkCanceled()
            } catch (e: ProcessCanceledException) {
                request.cancel()
                throw e
            }
            try {
                return request.future.get(15, TimeUnit.MILLISECONDS)
            } catch (_: TimeoutException) {
                if (System.currentTimeMillis() > deadline) {
                    request.cancel()
                    return null
                }
            } catch (e: ExecutionException) {
                return when (e.cause) {
                    is ResponseError, is ConnectionClosed -> null
                    else -> null
                }
            }
        }
    }

    companion object {
        fun get(project: Project): TrothProjectService = project.getService(TrothProjectService::class.java)

        const val PLUGIN_ID = "troth.editor"

        /** Answers after which a folder's row goes by its open files: an older Troth, a folder Troth does not have yet, or no Troth. */
        private val SAYING_NOTHING_OF_A_FOLDER = setOf("unsupported", "no-root", "not-running")

        /** The <version> the build writes into this plugin's own plugin.xml (public platform calls for it are internal API). */
        private const val COULD_NOT_START = "Troth could not be started."

        /** How long Connect Folder waits for Troth to start, and how often it looks. */
        private const val START_WAIT_MILLIS = 30_000L
        private const val START_POLL_MILLIS = 250L

        fun pluginVersion(): String = versionOfDescriptor

        private val versionOfDescriptor: String by lazy {
            val xml = TrothProjectService::class.java.getResourceAsStream("/META-INF/plugin.xml")?.use { String(it.readAllBytes(), Charsets.UTF_8) } ?: ""
            Regex("<version>\\s*([^<\\s]+)\\s*</version>").find(xml)?.groupValues?.get(1) ?: "dev"
        }
    }
}
