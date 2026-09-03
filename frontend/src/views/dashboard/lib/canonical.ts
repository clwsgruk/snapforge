import ButtonModule from "@canonical/react-components/dist/components/Button";
import CardModule from "@canonical/react-components/dist/components/Card";
import ChipModule from "@canonical/react-components/dist/components/Chip";
import EmptyStateModule from "@canonical/react-components/dist/components/EmptyState";
import IconModule from "@canonical/react-components/dist/components/Icon";
import NotificationModule from "@canonical/react-components/dist/components/Notifications";
import SearchBoxModule from "@canonical/react-components/dist/components/SearchBox";
import SpinnerModule from "@canonical/react-components/dist/components/Spinner";

const hasDefault = <T>(value: T | { default: T }): value is { default: T } =>
  typeof value === "object" && value !== null && "default" in value;

export const Button = hasDefault(ButtonModule) ? ButtonModule.default : ButtonModule;
export const Card = hasDefault(CardModule) ? CardModule.default : CardModule;
export const Chip = hasDefault(ChipModule) ? ChipModule.default : ChipModule;
export const EmptyState = hasDefault(EmptyStateModule) ? EmptyStateModule.default : EmptyStateModule;
export const Icon = hasDefault(IconModule) ? IconModule.default : IconModule;
export const Notification = hasDefault(NotificationModule) ? NotificationModule.default : NotificationModule;
export const SearchBox = hasDefault(SearchBoxModule) ? SearchBoxModule.default : SearchBoxModule;
export const Spinner = hasDefault(SpinnerModule) ? SpinnerModule.default : SpinnerModule;
