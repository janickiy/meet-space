export const LEGAL_PATHS = ["/privacy", "/delete-account", "/terms"] as const;
export type LegalPath = (typeof LEGAL_PATHS)[number];

export const LEGAL_PUBLISHER = "Alexandr Yanitskiy";
export const LEGAL_CONTACT = "janickiy@icloud.com";
export const LEGAL_REVISION = "2026-12-22";

export const legalPageCopy = {
  "/privacy": {
    title: "Политика конфиденциальности MeetSpace",
    description:
      "Какие данные обрабатывает MeetSpace для Android, куда они передаются и как запросить их удаление.",
  },
  "/delete-account": {
    title: "Удаление аккаунта MeetSpace",
    description:
      "Как удалить аккаунт и связанные данные через веб-версию MeetSpace или запросить удаление письмом.",
  },
  "/terms": {
    title: "Условия использования MeetSpace",
    description:
      "Правила общения, обмена файлами, проведения встреч и подачи жалоб в MeetSpace.",
  },
} satisfies Record<LegalPath, { title: string; description: string }>;
