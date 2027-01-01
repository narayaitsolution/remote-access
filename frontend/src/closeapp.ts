// Asks before the app closes, when the window's close button is used.
import { CloseApp, CloseQuestion } from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime';
import { t } from './i18n';
import { confirmDialog, errMsg, toast } from './ui';

let asking = false;

async function askToClose() {
  const question = await CloseQuestion();
  if (asking) return;
  asking = true;
  try {
    if (await confirmDialog(t('Tutup aplikasi'), question, t('Ya'))) await CloseApp();
  } finally {
    asking = false;
  }
}

export function confirmAppClose() {
  EventsOn('app:closeRequested', () => {
    askToClose().catch(error => toast(errMsg(error), 'error'));
  });
}
