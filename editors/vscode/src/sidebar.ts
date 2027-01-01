// Troth's view in the side bar: one row for each workspace folder, with its
// database and its state. The actions are the extension's commands, which the
// menus in package.json put beside a row and in its context menu.
import * as vscode from 'vscode';
import type { FolderRow, SideBarState } from './folders.ts';

const VIEW = 'troth.folders';
const STATE_KEY = 'troth.sideBar';
const DELAY_MS = 80;

/** A row of the view; its commands get it as their first argument. */
export interface FolderItem {
  folder: vscode.WorkspaceFolder;
  row: FolderRow;
}

export interface SideBarContent {
  state: SideBarState;
  items: FolderItem[];
}

export class SideBar implements vscode.TreeDataProvider<FolderItem>, vscode.Disposable {
  private readonly look: () => Promise<SideBarContent>;
  private readonly changed = new vscode.EventEmitter<void>();
  readonly onDidChangeTreeData = this.changed.event;
  private readonly view: vscode.TreeView<FolderItem>;
  private timer: NodeJS.Timeout | undefined;
  /** What is shown, for the integration test. */
  shown: SideBarContent = { state: 'starting', items: [] };

  constructor(look: () => Promise<SideBarContent>) {
    this.look = look;
    this.view = vscode.window.createTreeView(VIEW, { treeDataProvider: this });
  }

  dispose(): void {
    if (this.timer) clearTimeout(this.timer);
    this.view.dispose();
    this.changed.dispose();
  }

  /** Looks at the folders again, soon. VS Code asks for them only while the view is open. */
  schedule(): void {
    if (this.timer) clearTimeout(this.timer);
    this.timer = setTimeout(() => this.changed.fire(), DELAY_MS);
  }

  async getChildren(parent?: FolderItem): Promise<FolderItem[]> {
    if (parent) return [];
    this.shown = await this.look();
    await vscode.commands.executeCommand('setContext', STATE_KEY, this.shown.state);
    return this.shown.items;
  }

  getTreeItem({ folder, row }: FolderItem): vscode.TreeItem {
    const item = new vscode.TreeItem(folder.name);
    item.id = folder.uri.toString(); // keeps the selection while the state changes
    item.description = row.description;
    item.tooltip = [folder.uri.fsPath, row.description, row.tooltip].filter((line) => line !== '').join('\n');
    item.iconPath = new vscode.ThemeIcon(row.icon, colourOf(row));
    item.contextValue = row.kind;
    return item;
  }
}

function colourOf(row: FolderRow): vscode.ThemeColor | undefined {
  if (row.severity === 'normal' || row.kind === 'notConnected') return undefined; // nothing is wrong there
  return new vscode.ThemeColor(row.severity === 'error' ? 'list.errorForeground' : 'list.warningForeground');
}
