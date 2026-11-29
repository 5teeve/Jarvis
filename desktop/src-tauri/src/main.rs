// Cache la console sur Windows ; sans effet sur Linux, la cible actuelle.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    jarvis_desktop::run();
}
