package troth.jetbrains.toolwindow

import com.intellij.ide.DataManager
import com.intellij.ide.impl.HeadlessDataManager
import com.intellij.openapi.actionSystem.ActionGroup
import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.ActionUiKind
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.DefaultActionGroup
import com.intellij.openapi.actionSystem.Separator
import com.intellij.openapi.util.Disposer
import com.intellij.openapi.util.IconLoader
import com.intellij.openapi.wm.ToolWindowAnchor
import com.intellij.openapi.wm.ToolWindowEP
import com.intellij.testFramework.PlatformTestUtil
import com.intellij.testFramework.PsiTestUtil
import com.intellij.toolWindow.ToolWindowHeadlessManagerImpl
import com.intellij.ui.components.ActionLink
import com.intellij.util.ui.UIUtil
import java.io.File
import troth.jetbrains.OpenFiles
import troth.jetbrains.TrothPlatformTestBase
import troth.jetbrains.actions.SELECTED_FOLDER
import troth.jetbrains.stub.StubProcess

/** The tool window against the stub: its registration, its rows, and that showing it starts nothing. */
class TrothToolWindowTest : TrothPlatformTestBase() {
    private val registration get() = ToolWindowEP.EP_NAME.extensionList.single { it.id == "Troth" }

    override fun setUp() {
        super.setUp()
        // The actions are to see what the window's own components say is selected.
        HeadlessDataManager.fallbackToProductionDataManager(testRootDisposable)
    }

    /** Makes the folder on disk that holds the test's files a folder of the project, as the tests' own one is not on disk. */
    private fun addFolderOnDisk() {
        val folder = myFixture.tempDirFixture.getFile("")!!
        PsiTestUtil.addContentRoot(module, folder)
        Disposer.register(testRootDisposable) { PsiTestUtil.removeContentEntry(module, folder) }
    }

    /** The window's content, made as the IDE makes it, also when it opens with the window showing. */
    private fun openWindow(): TrothToolWindowPanel {
        val window = ToolWindowHeadlessManagerImpl.MockToolWindow(project)
        Disposer.register(testRootDisposable, window.disposable)
        TrothToolWindowFactory().createToolWindowContent(project, window)
        return window.contentManager.contents.single().component as TrothToolWindowPanel
    }

    private fun rowOf(panel: TrothToolWindowPanel) = panel.folderList.selectedValue

    private fun toolbarEvent(actionId: String, panel: TrothToolWindowPanel): AnActionEvent {
        val action = ActionManager.getInstance().getAction(actionId)
        val context = DataManager.getInstance().getDataContext(panel.folderList)
        return AnActionEvent.createEvent(action, context, null, "test", ActionUiKind.TOOLBAR, null).also(action::update)
    }

    fun testItIsOnTheRightWithAnIconForEachThemeAndSize() {
        assertEquals(ToolWindowAnchor.RIGHT.toString(), registration.anchor)
        assertEquals(TrothToolWindowFactory::class.java.name, registration.factoryClass)
        val icon = IconLoader.findIcon(registration.icon!!, javaClass.classLoader)!!
        assertEquals(13 to 13, icon.iconWidth to icon.iconHeight)
        for (variant in listOf("", "_dark", "@20x20", "@20x20_dark")) {
            assertNotNull(variant, javaClass.getResource("/icons/trothToolWindow$variant.svg"))
        }
    }

    fun testItsButtonsAreTheActionsThereAreAndHaveIcons() {
        val manager = ActionManager.getInstance()
        val buttons = (manager.getAction("Troth.ToolWindow.Toolbar") as DefaultActionGroup).getChildren(manager).filter { it !is Separator }
        assertEquals(
            listOf("Troth.ChooseDatabase", "Troth.BindFolder", "Troth.ExplainTarget", "Troth.OpenInTroth", "Troth.Restart", "Troth.DisconnectFolder"),
            buttons.map(manager::getId),
        )
        for (button in buttons) assertNotNull(manager.getId(button), button.templatePresentation.icon)
    }

    fun testShowingItStartsNothing() {
        service.stopNow()
        val startedLog = File(StubProcess.newLog().path).apply { delete() }
        service.commandOverride = StubProcess.command(startedLog)
        val panel = openWindow()
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
        Thread.sleep(300)
        PlatformTestUtil.dispatchAllEventsInIdeEventQueue()
        assertTrue(panel.isShowingFolders)
        assertFalse(service.isReady)
        assertFalse("the link was started", startedLog.exists())
    }

    fun testTheRowShowsTheFoldersDatabaseAndFollowsAChoice() {
        val panel = openWindow()
        waitFor("the folder's database") { rowOf(panel).state == "Local SQL / Billing" }
        for (button in listOf("Troth.ExplainTarget", "Troth.OpenInTroth")) assertTrue(button, toolbarEvent(button, panel).presentation.isEnabled)

        val choose = ActionManager.getInstance().getAction("Troth.ChooseDatabase") as ActionGroup
        val database = choose.getChildren(toolbarEvent("Troth.ChooseDatabase", panel)).single { it.templatePresentation.text?.startsWith("old_archive") == true }
        database.actionPerformed(AnActionEvent.createEvent(database, DataManager.getInstance().getDataContext(panel.folderList), null, "test", ActionUiKind.NONE, null))
        waitFor("the chosen database") { rowOf(panel).state == "Local SQL / old_archive" }
    }

    fun testWithAnOlderTrothTheRowFollowsTheOpenFile() {
        startStub(listOf("old"))
        waitFor("the link") { service.linkStatus.state == "running" }
        addFolderOnDisk()
        val panel = openWindow()
        val folder = myFixture.tempDirFixture.getFile("")!!.name
        waitFor("a row for each folder") { service.workspaceFolders().any { it.name == folder } && panel.folderList.itemsCount == service.workspaceFolders().size }
        panel.folderList.selectedIndex = service.workspaceFolders().indexOfFirst { it.name == folder }
        assertEquals(FolderRow.NO_FILE_OPEN, rowOf(panel).state)
        assertFalse(toolbarEvent("Troth.ExplainTarget", panel).presentation.isEnabled)
        val asked = stubLines().size

        myFixture.configureByText("a.sql", "SELECT 1")
        waitFor("the database") { rowOf(panel).state == "Local SQL / Billing" }
        assertTrue(toolbarEvent("Troth.ExplainTarget", panel).presentation.isEnabled)
        assertFalse("only what the plugin asks anyway", stubLines().drop(asked).any { it.startsWith("troth/choices") || it.startsWith("troth/explainTarget") })

        OpenFiles.of(project).closeFile(myFixture.file.virtualFile)
        waitFor("the row without a file") { rowOf(panel).state == FolderRow.NO_FILE_OPEN }
    }

    fun testActionsAreAboutTheSelectedFolder() {
        val panel = openWindow()
        val context = DataManager.getInstance().getDataContext(panel.folderList)
        assertEquals(rowOf(panel).folder, context.getData(SELECTED_FOLDER))
        ActionManager.getInstance().tryToExecute(ActionManager.getInstance().getAction("Troth.BindFolder"), null, panel.folderList, "test", true)
        waitFor("the request") { stubLines().contains("troth/requestBinding") }
    }

    fun testADisconnectedProjectIsConnectedAgainFromItsRow() {
        val panel = openWindow()
        service.disconnect()
        waitFor("the row") { rowOf(panel).state == "disconnected" }
        val button = toolbarEvent("Troth.DisconnectFolder", panel).presentation
        assertTrue("greyed out, not gone", button.isVisible && !button.isEnabled)
        panel.takeStep()
        waitFor("the new connection") { service.isReady && rowOf(panel).state == "Local SQL / Billing" }
    }

    fun testWithTrothNotRunningItOffersToStartIt() {
        startStub(listOf("state=not-running"))
        waitFor("the link's state") { service.linkStatus.state == "not-running" }
        val panel = openWindow()
        assertFalse(panel.isShowingFolders)
        val link = UIUtil.findComponentOfType(panel, ActionLink::class.java)!!
        assertSame(link, panel.focusTarget)
        assertEquals("Start Troth", link.text)
        assertFalse("not before it is pressed", stubLines().contains("troth/startProgram"))
        link.doClick()
        waitFor("the start") { stubLines().contains("troth/startProgram") }
    }

    fun testConnectFolderWaitsForALinkThatIsNotUpYet() {
        service.stopNow()
        log = StubProcess.newLog()
        service.commandOverride = StubProcess.command(log)
        val warnings = mutableListOf<String>()
        var isLinked = false
        service.whenLinked({ synchronized(warnings) { warnings += it } }) { isLinked = true }
        waitFor("the link, or a warning") { isLinked || synchronized(warnings) { warnings.isNotEmpty() } }
        assertEquals(emptyList<String>(), warnings)
    }
}
