import * as vscode from 'vscode';
import { Troth } from './controller.ts';

export function activate(context: vscode.ExtensionContext) {
  const troth = new Troth();
  troth.register(context);
  return troth.api();
}

export function deactivate(): void {}
