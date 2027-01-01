package troth.jetbrains.toolwindow

import com.intellij.icons.AllIcons
import com.intellij.ide.DataManager
import com.intellij.openapi.Disposable
import com.intellij.openapi.actionSystem.ActionGroup
import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.DataSink
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.options.ShowSettingsUtil
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.SimpleToolWindowPanel
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.ui.CollectionListModel
import com.intellij.ui.ColoredListCellRenderer
import com.intellij.ui.DoubleClickListener
import com.intellij.ui.PopupHandler
import com.intellij.ui.ScrollPaneFactory
import com.intellij.ui.SimpleTextAttributes
import com.intellij.ui.TreeUIHelper
import com.intellij.ui.components.ActionLink
import com.intellij.ui.components.JBList
import com.intellij.ui.dsl.builder.MAX_LINE_LENGTH_WORD_WRAP
import com.intellij.ui.dsl.builder.panel
import com.intellij.util.ui.JBUI
import com.intellij.util.ui.UIUtil
import java.awt.Component
import java.awt.Point
import java.awt.event.KeyEvent
import java.awt.event.MouseEvent
import javax.swing.JComponent
import javax.swing.JList
import javax.swing.KeyStroke
import javax.swing.ListSelectionModel
import troth.jetbrains.TrothConfigurable
import troth.jetbrains.TrothProjectService
import troth.jetbrains.TrothStatusListener
import troth.jetbrains.actions.SELECTED_FOLDER
import troth.jetbrains.actions.warn
import troth.jetbrains.protocol.StatusText
import troth.jetbrains.protocol.TrothStatus

/**
 * The project's folders with the database each one uses, below Troth's
 * actions. With Troth not running, a sentence and a link that starts it stand
 * in their place. It shows what [TrothProjectService] has heard, as the status
 * bar does; only what the user does here asks Troth for anything.
 */
class TrothToolWindowPanel(private val project: Project, parent: Disposable) : SimpleToolWindowPanel(true, true) {
    private val service = TrothProjectService.get(project)
    private val rows = CollectionListModel<FolderRow>()
    internal val folderList = JBList(rows)
    private val folderView = ScrollPaneFactory.createScrollPane(folderList, true)
    private val startLink = ActionLink("Start Troth") { runAction("Troth.StartTroth", it.source as JComponent) }
    private val notRunningView = notRunningView()

    /** Where the keyboard goes when the window is opened. */
    val focusTarget: JComponent get() = if (isShowingFolders) folderList else startLink

    internal val isShowingFolders: Boolean get() = content === folderView

    init {
        setUpFolderList()
        toolbar = ActionManager.getInstance().createActionToolbar(PLACE, actionGroup("Troth.ToolWindow.Toolbar"), true)
            .apply { targetComponent = this@TrothToolWindowPanel }.component
        project.messageBus.connect(parent).subscribe(TrothStatusListener.TOPIC, TrothStatusListener(::showStatus))
        showStatus()
    }

    /** Tells the actions which folder they are about. */
    override fun uiDataSnapshot(sink: DataSink) {
        super.uiDataSnapshot(sink)
        sink[SELECTED_FOLDER] = folderList.selectedValue?.folder
    }

    // --- what is shown -------------------------------------------------------

    private fun showStatus() {
        val status = service.projectStatus()
        showRows(service.workspaceFolders().map { FolderRow.of(it, status, service.statusOfFolder(it), service.statusesIn(it)) })
        showView(if (status?.state == "not-running") notRunningView else folderView)
    }

    /** Puts [now] in the list and keeps the selected folder; some folder is always selected, for the toolbar. */
    private fun showRows(now: List<FolderRow>) {
        if (rows.items == now) return
        val selected = folderList.selectedValue?.folder
        rows.replaceAll(now)
        folderList.selectedIndex = now.indexOfFirst { it.folder == selected }.coerceAtLeast(0)
    }

    private fun showView(view: JComponent) {
        if (content === view) return
        val hadFocus = UIUtil.isFocusAncestor(this)
        setContent(view)
        if (hadFocus) focusTarget.requestFocusInWindow()
    }

    private fun notRunningView(): JComponent = panel {
        row { text(StatusText.advice(TrothStatus.local("not-running", "")), MAX_LINE_LENGTH_WORD_WRAP) }
        row { cell(startLink) }
    }.apply { border = JBUI.Borders.empty(12) }

    private fun setUpFolderList() {
        folderList.selectionMode = ListSelectionModel.SINGLE_SELECTION
        folderList.cellRenderer = FolderRowRenderer()
        folderList.emptyText.text = "This project has no folder on disk."
        folderList.accessibleContext.accessibleName = "Project folders and their databases"
        TreeUIHelper.getInstance().installListSpeedSearch(folderList) { it.folder.name }
        folderList.registerKeyboardAction({ takeStep() }, KeyStroke.getKeyStroke(KeyEvent.VK_ENTER, 0), JComponent.WHEN_FOCUSED)
        object : DoubleClickListener() {
            override fun onDoubleClick(event: MouseEvent): Boolean = selectRowAt(event.point).also { if (it) takeStep() }
        }.installOn(folderList)
        folderList.addMouseListener(object : PopupHandler() {
            override fun invokePopup(component: Component, x: Int, y: Int) {
                selectRowAt(Point(x, y))
                val menu = ActionManager.getInstance().createActionPopupMenu(PLACE, actionGroup("Troth.ToolWindow.Popup"))
                menu.setTargetComponent(folderList)
                menu.component.show(component, x, y)
            }
        })
    }

    /** Selects the row at [point]; false below the last row. */
    private fun selectRowAt(point: Point): Boolean {
        val index = folderList.locationToIndex(point)
        if (index < 0 || !folderList.getCellBounds(index, index).contains(point)) return false
        folderList.selectedIndex = index
        return true
    }

    // --- what the user does --------------------------------------------------

    /** Enter or a double-click on the selected row. */
    internal fun takeStep() {
        when (folderList.selectedValue?.step) {
            RowStep.CHOOSE_DATABASE -> chooseDatabase()
            RowStep.CONNECT_FOLDER -> runAction("Troth.BindFolder", folderList)
            RowStep.EXPLAIN_TARGET -> runAction("Troth.ExplainTarget", folderList)
            RowStep.OPEN_IN_TROTH -> runAction("Troth.OpenInTroth", folderList)
            RowStep.RESTART_CONNECTION -> runAction("Troth.Restart", folderList)
            RowStep.RECONNECT_PROJECT -> runAction("Troth.ConnectFolder", folderList)
            RowStep.OPEN_SETTINGS -> ShowSettingsUtil.getInstance().showSettingsDialog(project, TrothConfigurable::class.java)
            RowStep.NOTHING, null -> Unit
        }
    }

    /** With no SQL file open yet the link is started first, as its menu is asked of Troth. */
    private fun chooseDatabase() = service.whenLinked(warn(project)) {
        ApplicationManager.getApplication().invokeLater({ if (isShowingFolders && folderList.isShowing) showDatabases() }, project.disposed)
    }

    private fun showDatabases() {
        val context = DataManager.getInstance().getDataContext(folderList)
        JBPopupFactory.getInstance()
            .createActionGroupPopup("Troth Database", actionGroup("Troth.ChooseDatabase"), context, JBPopupFactory.ActionSelectionAid.SPEEDSEARCH, true)
            .showInBestPositionFor(context)
    }

    private fun runAction(id: String, source: JComponent) {
        val actions = ActionManager.getInstance()
        actions.tryToExecute(actions.getAction(id), null, source, PLACE, true)
    }

    private fun actionGroup(id: String) = ActionManager.getInstance().getAction(id) as ActionGroup

    private companion object {
        const val PLACE = "TrothToolWindow"
    }
}

/** The folder's name, then its database or state in grey. */
private class FolderRowRenderer : ColoredListCellRenderer<FolderRow>() {
    override fun customizeCellRenderer(list: JList<out FolderRow>, row: FolderRow, index: Int, selected: Boolean, hasFocus: Boolean) {
        icon = AllIcons.Nodes.Folder
        append(row.folder.name)
        append("  ${row.state}", SimpleTextAttributes.GRAYED_ATTRIBUTES)
        toolTipText = row.advice
    }
}
