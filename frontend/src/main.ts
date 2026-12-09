import "./styles/theme.css";
import App from "./App.svelte";

const target = document.getElementById("app");
if (!target) throw new Error("找不到 #app 挂载点");

const app = new App({ target });

export default app;
