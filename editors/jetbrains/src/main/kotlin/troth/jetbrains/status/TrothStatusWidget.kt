package troth.jetbrains.status

import com.intellij.openapi.actionSystem.ActionGroup
import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.impl.SimpleDataContext
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.popup.JBPopup
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.wm.StatusBar
import com.intellij.openapi.wm.StatusBarWidget
import com.intellij.openapi.wm.StatusBarWidgetFactory
import troth.jetbrains.OpenFiles
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothProjectService
import troth.jetbrains.TrothStatusListener
import troth.jetbrains.protocol.StatusText

class TrothStatusWidgetFactory : StatusBarWidgetFactory {
    override fun getId() = TrothStatusWidget.ID

    override fun getDisplayName() = "Troth"

    override fun isAvailable(project: Project) = true

    override fun createWidget(project: Project): StatusBarWidget = TrothStatusWidget(project)
}

/**
 * "Troth · Billing ▾" for the selected file, from `troth/status`
 * and `troth/statusChanged`. Clicking it opens Troth's actions.
 */
class TrothStatusWidget(private val project: Project) : StatusBarWidget, StatusBarWidget.MultipleTextValuesPresentation {
    private var statusBar: StatusBar? = null

    override fun ID() = ID

    override fun getPresentation(): StatusBarWidget.WidgetPresentation = this

    override fun install(statusBar: StatusBar) {
        this.statusBar = statusBar
        project.messageBus.connect(this).subscribe(TrothStatusListener.TOPIC, TrothStatusListener { statusBar.updateWidget(ID) })
    }

    override fun dispose() {
        statusBar = null
    }

    private fun selectedFile() = OpenFiles.of(project).selectedFiles.firstOrNull()

    override fun getSelectedValue(): String? {
        val file = selectedFile()
        if (!TrothFiles.isTrothFile(file)) return null // hidden for files Troth does not read
        val status = TrothProjectService.get(project).statusOf(file)
        if (StatusText.isQuiet(TrothFiles.isCode(TrothFiles.languageOf(file)), status)) return null
        return text(status)
    }

    override fun getTooltipText(): String? {
        val file = selectedFile() ?: return null
        if (!TrothFiles.isTrothFile(file)) return null
        return StatusText.advice(TrothProjectService.get(project).statusOf(file))
    }

    override fun getPopup(): JBPopup? {
        val group = ActionManager.getInstance().getAction("Troth.Group") as? ActionGroup ?: return null
        val context = SimpleDataContext.builder()
            .add(CommonDataKeys.PROJECT, project)
            .add(CommonDataKeys.VIRTUAL_FILE, selectedFile())
            .add(CommonDataKeys.EDITOR, OpenFiles.of(project).selectedTextEditor)
            .build()
        val file = selectedFile()
        val title = StatusText.advice(TrothProjectService.get(project).statusOf(file))
        return JBPopupFactory.getInstance().createActionGroupPopup(title, group, context, JBPopupFactory.ActionSelectionAid.SPEEDSEARCH, true)
    }

    companion object {
        const val ID = "troth.status"

        fun text(status: troth.jetbrains.protocol.TrothStatus): String = StatusText.widget(status) + " ▾"
    }
}
