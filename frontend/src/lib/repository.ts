// defaultControllerRepository supports legacy and visual responses that predate controller_repository.
export const defaultControllerRepository = "clwsgruk/snapforge";

// repositoryName returns the unqualified name used for repository identity in the UI.
export const repositoryName = (repository: string): string => repository.split("/").at(-1) ?? repository;
