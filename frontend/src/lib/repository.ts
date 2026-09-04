// repositoryName returns the unqualified name used for repository identity in the UI.
export const repositoryName = (repository: string): string => repository.split("/").at(-1) ?? repository;
