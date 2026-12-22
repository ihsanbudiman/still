declare global {
  namespace App {
    interface PageState {
      issuePanelKey?: string;
      issuePanelBack?: boolean;
      reportOrigin?: { key: string; eventSeq?: string };
      timeline?: { project: string; collapsed: string[] };
    }
  }
}

export {};
